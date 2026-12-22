package core

import "testing"

func TestAutoCapture(t *testing.T) {
	for _, c := range []struct{ desktop, wayland, want string }{
		{"niri", "wayland-1", "wlr"},
		{"sway:wlroots", "wayland-1", "wlr"},
		{"Hyprland", "wayland-1", "wlr"},
		{"KDE", "wayland-0", ""},
		{"ubuntu:GNOME", "wayland-0", ""},
		{"XFCE", "", "x11"},
	} {
		if got := autoCapture(c.desktop, c.wayland); got != c.want {
			t.Errorf("autoCapture(%q, %q) = %q, want %q", c.desktop, c.wayland, got, c.want)
		}
	}
}
