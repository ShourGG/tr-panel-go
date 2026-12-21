//go:build windows

package api

import "os"

// processUmask is the file mode creation mask the panel runs with. Windows
// has none.
var processUmask os.FileMode
