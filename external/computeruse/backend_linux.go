//go:build computeruse && linux && !android

package computeruse

func backendMatches(backend string, d driver) bool {
	switch backend {
	case "auto":
		return true
	case "xorg":
		_, ok := d.(*xorgDesktop)
		return ok
	case "wayland":
		_, ok := d.(*waylandDriver)
		return ok
	default:
		return false
	}
}
