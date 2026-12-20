package main

import (
	"fmt"
	"syscall"
)

var (
	dll  = syscall.NewLazyDLL("user32.dll")
	proc = dll.NewProc("GetSystemMetrics")
)

func main() {
	r1, _, _ := proc.Call(0)
	fmt.Println(r1)
}
