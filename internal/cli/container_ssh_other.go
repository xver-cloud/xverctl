//go:build windows

package cli

import "context"

func watchTerminalResize(_ context.Context, _ int, _ func(cols, rows int)) func() {
	return func() {}
}
