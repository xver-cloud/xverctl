//go:build !windows

package cli

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"
)

func watchTerminalResize(ctx context.Context, fd int, onResize func(cols, rows int)) func() {
	ch := make(chan os.Signal, 2)
	signal.Notify(ch, syscall.SIGWINCH)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-ch:
				if !ok {
					return
				}
				if cols, rows, err := term.GetSize(fd); err == nil {
					onResize(cols, rows)
				}
			}
		}
	}()
	return func() {
		signal.Stop(ch)
		close(ch)
	}
}
