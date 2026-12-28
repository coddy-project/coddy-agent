//go:build !unix

package extensionviews

import "os"

const workspaceReadFlags = os.O_RDONLY
