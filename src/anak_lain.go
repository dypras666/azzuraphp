//go:build !linux

package main

import (
	"os"
	"syscall"
)

func aturAnak() *syscall.SysProcAttr { return nil }

func sapu(int) {}

func kunciFolder(*os.File) {}
