//go:build windows

package main

import (
	"os/exec"
	"syscall"
	"unsafe"
)

// lowPower puts the app in Windows "efficiency mode", like the leaf in Task Manager: low
// priority, so it never gets in the way of whatever Jacob is doing on the laptop, and EcoQoS,
// so Windows runs it on power-saving cores at low clock speed. It's idle almost all the time
// anyway; answers to friends take a few milliseconds longer at most.
func lowPower() {
	k := syscall.NewLazyDLL("kernel32.dll")
	self, _ := syscall.GetCurrentProcess()
	const idlePriority = 0x40 // IDLE_PRIORITY_CLASS, shown as "Low"
	k.NewProc("SetPriorityClass").Call(uintptr(self), idlePriority)

	set := k.NewProc("SetProcessInformation")
	if set.Find() != nil {
		return // older Windows
	}
	const processPowerThrottling = 4 // PROCESS_INFORMATION_CLASS
	// PROCESS_POWER_THROTTLING_STATE{Version, ControlMask, StateMask}: EXECUTION_SPEED (0x1) is
	// EcoQoS; IGNORE_TIMER_RESOLUTION (0x4, Windows 11) also stops it raising the system timer rate.
	for _, mask := range []uint32{0x1 | 0x4, 0x1} {
		state := [3]uint32{1, mask, mask}
		if ok, _, _ := set.Call(uintptr(self), processPowerThrottling, uintptr(unsafe.Pointer(&state)), unsafe.Sizeof(state)); ok != 0 {
			return
		}
	}
}

// normalPriority starts cmd at normal priority instead of inheriting the app's low one, so a
// browser the app opens doesn't end up running slowly.
func normalPriority(cmd *exec.Cmd) {
	const normalPriorityClass = 0x20
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: normalPriorityClass}
}
