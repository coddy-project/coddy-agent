//go:build http && swarm && !unix && !windows

package agent

import "os"

const remoteEvalOpenFlags = os.O_RDONLY

func remoteEvalSingleLink(*os.File, os.FileInfo) bool { return false }
