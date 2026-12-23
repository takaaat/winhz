package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

var (
	dll                         = syscall.NewLazyDLL("user32.dll")
	procEnumDisplayDevices      = dll.NewProc("EnumDisplayDevicesW")
	procEnumDisplaySettings     = dll.NewProc("EnumDisplaySettingsW")
	procChangeDisplaySettingsEx = dll.NewProc("ChangeDisplaySettingsExW")
	procGetForegroundWindow     = dll.NewProc("GetForegroundWindow")
	procMonitorFromWindow       = dll.NewProc("MonitorFromWindow")
	procGetCursorPos            = dll.NewProc("GetCursorPos")
	procMonitorFromPoint        = dll.NewProc("MonitorFromPoint")
	procGetMonitorInfo          = dll.NewProc("GetMonitorInfoW")
	procMessageBox              = dll.NewProc("MessageBoxW")
)

type displayDevice struct {
	Cb           uint32
	DeviceName   [32]uint16
	DeviceString [128]uint16
	StateFlags   uint32
	DeviceID     [128]uint16
	DeviceKey    [128]uint16
}

type deviceMode struct {
	dmDeviceName       [32]uint16
	dmSpecVersion      uint16
	dmDriverVersion    uint16
	dmSize             uint16
	dmDriverExtra      uint16
	dmFields           uint32
	_union1            [16]byte
	dmColor            int16
	dmDuplex           int16
	dmYResolution      int16
	dmTTOption         int16
	dmCollate          int16
	dmFormName         [32]uint16
	dmLogPixels        uint16
	dmBitsPerPel       uint32
	dmPelsWidth        uint32
	dmPelsHeight       uint32
	dmDisplayFlags     uint32
	dmDisplayFrequency uint32
	dmICMMethod        uint32
	dmICMIntent        uint32
	dmMediaType        uint32
	dmDitherType       uint32
	dmReserved1        uint32
	dmReserved2        uint32
	dmPanningWidth     uint32
	dmPanningHeight    uint32
}

type monitorInfoEx struct {
	cbSize    uint32
	rcMonitor [4]int32
	rcWork    [4]int32
	dwFlags   uint32
	szDevice  [32]uint16
}

const (
	attachedToDesktop = 0x1
	primaryDevice     = 0x4

	enumCurrentSettings = 0xFFFFFFFF

	dmFieldPelsWidth        = 0x80000
	dmFieldPelsHeight       = 0x100000
	dmFieldDisplayFrequency = 0x400000

	cdsUpdateRegistry = 0x1
	cdsTest           = 0x2

	dispChangeSuccessful = 0
	dispChangeRestart    = 1

	monitorDefaultToNearest = 2

	mbIconError       = 0x10
	mbIconInformation = 0x40
)

func monitorFromForeground() uintptr {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return 0
	}
	monitor, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest)
	return monitor
}

func monitorFromCursor() uintptr {
	var pt struct{ x, y int32 }
	if ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return 0
	}
	packed := uint64(uint32(pt.x)) | uint64(uint32(pt.y))<<32
	monitor, _, _ := procMonitorFromPoint.Call(uintptr(packed), monitorDefaultToNearest)
	return monitor
}

func activeMonitor() uintptr {
	if monitor := monitorFromForeground(); monitor != 0 {
		return monitor
	}
	return monitorFromCursor()
}

func deviceName(monitor uintptr) (string, error) {
	var mi monitorInfoEx
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return "", errors.New("モニター情報を取得できませんでした")
	}
	return syscall.UTF16ToString(mi.szDevice[:]), nil
}

func displaySettings(name *uint16, index uint32) (deviceMode, bool) {
	var dm deviceMode
	dm.dmSize = uint16(unsafe.Sizeof(dm))
	ok, _, _ := procEnumDisplaySettings.Call(
		uintptr(unsafe.Pointer(name)), uintptr(index), uintptr(unsafe.Pointer(&dm)))
	return dm, ok != 0
}

func supportedRates(name *uint16, current deviceMode) []uint32 {
	var rates []uint32
	for i := uint32(0); ; i++ {
		dm, ok := displaySettings(name, i)
		if !ok {
			break
		}
		if dm.dmPelsWidth == current.dmPelsWidth && dm.dmPelsHeight == current.dmPelsHeight {
			rates = append(rates, dm.dmDisplayFrequency)
		}
	}
	slices.Sort(rates)
	return slices.Compact(rates)
}

func changeSettings(name *uint16, dm *deviceMode, flags uintptr) int32 {
	r1, _, _ := procChangeDisplaySettingsEx.Call(
		uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(dm)), 0, flags, 0)
	return int32(r1)
}

func setRefreshRate(device string, hz uint32) error {
	name, err := syscall.UTF16PtrFromString(device)
	if err != nil {
		return err
	}
	dm, ok := displaySettings(name, enumCurrentSettings)
	if !ok {
		return fmt.Errorf("%s の現在の設定を取得できませんでした", device)
	}
	if rates := supportedRates(name, dm); !slices.Contains(rates, hz) {
		return fmt.Errorf("%s は %dx%d で %d Hz に対応していません\n対応: %v",
			device, dm.dmPelsWidth, dm.dmPelsHeight, hz, rates)
	}

	dm.dmDisplayFrequency = hz
	dm.dmFields = dmFieldPelsWidth | dmFieldPelsHeight | dmFieldDisplayFrequency
	if code := changeSettings(name, &dm, cdsTest); code != dispChangeSuccessful {
		return fmt.Errorf("%s を %d Hz に変更できません (code %d)", device, hz, code)
	}
	switch code := changeSettings(name, &dm, cdsUpdateRegistry); code {
	case dispChangeSuccessful:
		return nil
	case dispChangeRestart:
		return errors.New("変更を反映するには再起動が必要です")
	default:
		return fmt.Errorf("%s の変更に失敗しました (code %d)", device, code)
	}
}

func listDisplays() string {
	var sb strings.Builder
	for i := 0; ; i++ {
		var dd displayDevice
		dd.Cb = uint32(unsafe.Sizeof(dd))
		r1, _, _ := procEnumDisplayDevices.Call(0, uintptr(i), uintptr(unsafe.Pointer(&dd)), 0)
		if r1 == 0 {
			break
		}
		if dd.StateFlags&attachedToDesktop == 0 {
			continue
		}
		dm, ok := displaySettings(&dd.DeviceName[0], enumCurrentSettings)
		if !ok {
			continue
		}
		primary := ""
		if dd.StateFlags&primaryDevice != 0 {
			primary = " (primary)"
		}
		fmt.Fprintf(&sb, "%s%s: %d Hz %v\n", syscall.UTF16ToString(dd.DeviceName[:]), primary,
			dm.dmDisplayFrequency, supportedRates(&dd.DeviceName[0], dm))
	}
	return sb.String()
}

func messageBox(text string, icon uintptr) {
	t, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	title, _ := syscall.UTF16PtrFromString("hz")
	procMessageBox.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(title)), icon)
}

func run(arg string) error {
	hz, err := strconv.ParseUint(arg, 10, 32)
	if err != nil || hz <= 1 {
		return fmt.Errorf("周波数が正しくありません: %q\n使い方: hz 120", arg)
	}
	monitor := activeMonitor()
	if monitor == 0 {
		return errors.New("対象のモニターを特定できませんでした")
	}
	device, err := deviceName(monitor)
	if err != nil {
		return err
	}
	return setRefreshRate(device, uint32(hz))
}

func main() {
	if len(os.Args) != 2 {
		messageBox("使い方: hz 120\n\n"+listDisplays(), mbIconInformation)
		return
	}
	if err := run(os.Args[1]); err != nil {
		messageBox(err.Error(), mbIconError)
		os.Exit(1)
	}
}
