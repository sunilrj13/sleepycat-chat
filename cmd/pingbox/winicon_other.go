//go:build !windows

package main

func applyWindowIcons(_ string) {}

func setDropHandler(_ func([]string)) {}
