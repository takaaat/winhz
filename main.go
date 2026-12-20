package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	dll  = syscall.NewLazyDLL("user32.dll")
	proc = dll.NewProc("EnumDisplayDevicesW")
)

type displayDevice struct {
	Cb           uint32
	DeviceName   [32]uint16
	DeviceString [128]uint16
	StateFlags   uint32
	DeviceID     [128]uint16
	DeviceKey    [128]uint16
}

const (
	attachedToDesktop = 0x1
	primaryDevice = 0x4
)

func main() {
	var dd displayDevice
	dd.Cb = uint32(unsafe.Sizeof(dd))
	i := 0
	for {
		r1, _, _ := proc.Call(0, uintptr(i), uintptr(unsafe.Pointer(&dd)), 0)
		if r1 == 0 {
			break
		}
		fmt.Println(
			syscall.UTF16ToString(dd.DeviceName[:]),
			syscall.UTF16ToString(dd.DeviceString[:]),
			dd.StateFlags&attachedToDesktop != 0,
			dd.StateFlags&primaryDevice != 0,
		)
		i++
	}
}
