//go:build tools

// Package build only names what build.sh builds, so that go.mod keeps its version.
package build

import _ "tailscale.com/cmd/tailscaled"
