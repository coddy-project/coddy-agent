//go:build computeruse && (!linux || android)

package computeruse

func backendMatches(backend string, _ driver) bool { return backend == "auto" || backend == "native" }
