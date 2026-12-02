//go:build !windows

package main

import "os/exec"

func lowPower() {}

func normalPriority(*exec.Cmd) {}
