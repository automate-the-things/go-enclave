//go:build !linux

package inteltdx

// hostOS has no TDX guest driver off Linux: detection reports the platform.
func hostOS() guestOS { return guestOS{} }
