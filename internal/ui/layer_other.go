//go:build !linux

package ui

import "github.com/egoist/mygo"

func isLayer(*mygo.Window) bool { return false }

func showWithoutKeyboard(win *mygo.Window) { win.ShowInactive() }
