//go:build !linux

package main

import "syscall"

func aturAnak() *syscall.SysProcAttr { return nil }

func sapu(int) {}
