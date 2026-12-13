package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"

	"github.com/gorilla/websocket"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/xver-cloud/xverctl/internal/api"
)

type execTicketResponse struct {
	Ticket    string `json:"ticket"`
	WSURL     string `json:"ws_url"`
	ExpiresIn int    `json:"expires_in"`
}

type execControlMsg struct {
	Type    string `json:"type"`
	Cols    int    `json:"cols,omitempty"`
	Rows    int    `json:"rows,omitempty"`
	Code    int    `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

func (a *app) containerSSHCmd() *cobra.Command {
	var noTTY bool
	cmd := &cobra.Command{
		Use:     "ssh <id-or-name> [-- <command...>]",
		Aliases: []string{"exec", "shell"},
		Short:   "Open an interactive shell or run a command inside a running container app",
		Long: `Connects directly to a running container app over a single-use authenticated WebSocket
session (similar to 'railway ssh' or 'kubectl exec').

Without a command, opens an interactive shell (bash if installed, otherwise sh) with full TTY
and window resize support. With a command after '--', runs that command and exits with its
exit code. Requires a token with containers:manage.`,
		Example: `  xverctl container ssh flowise-491v
  xverctl container ssh flowise-491v -- ls -la /home/coder
  xverctl container ssh flowise-491v -- cat /home/coder/.config/code-server/config.yaml`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.api()
			if err != nil {
				return err
			}
			id, err := a.resolveContainer(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}

			res, err := c.Do(cmd.Context(), api.Request{
				Method: http.MethodPost,
				Path:   "/containers/" + url.PathEscape(id) + "/exec/ticket",
			})
			if err != nil {
				return err
			}
			var ticket execTicketResponse
			if err := json.Unmarshal(res.Body, &ticket); err != nil {
				return fmt.Errorf("decode exec ticket: %w", err)
			}
			if ticket.WSURL == "" {
				return errors.New("server returned an empty exec WebSocket URL")
			}

			remoteCmd := args[1:]
			isTerminal := !noTTY && len(remoteCmd) == 0 && term.IsTerminal(int(os.Stdin.Fd()))

			wsURL, err := url.Parse(ticket.WSURL)
			if err != nil {
				return fmt.Errorf("parse exec WebSocket URL: %w", err)
			}
			q := wsURL.Query()
			if isTerminal {
				q.Set("tty", "true")
				if cols, rows, terr := term.GetSize(int(os.Stdin.Fd())); terr == nil && cols > 0 && rows > 0 {
					q.Set("cols", strconv.Itoa(cols))
					q.Set("rows", strconv.Itoa(rows))
				}
			} else {
				q.Set("tty", "false")
			}
			if len(remoteCmd) > 0 {
				encoded, err := json.Marshal(remoteCmd)
				if err != nil {
					return err
				}
				q.Set("cmd", string(encoded))
			}
			wsURL.RawQuery = q.Encode()

			conn, resp, err := websocket.DefaultDialer.DialContext(cmd.Context(), wsURL.String(), nil)
			if err != nil {
				if resp != nil {
					return fmt.Errorf("connect container ssh (HTTP %d): %w", resp.StatusCode, err)
				}
				return fmt.Errorf("connect container ssh: %w", err)
			}
			defer conn.Close()

			if isTerminal {
				oldState, err := term.MakeRaw(int(os.Stdin.Fd()))
				if err != nil {
					return fmt.Errorf("enable raw terminal mode: %w", err)
				}
				defer func() { _ = term.Restore(int(os.Stdin.Fd()), oldState) }()
			}

			var writeMu sync.Mutex
			sendBinary := func(b []byte) error {
				writeMu.Lock()
				defer writeMu.Unlock()
				return conn.WriteMessage(websocket.BinaryMessage, b)
			}
			sendResize := func(cols, rows int) {
				if cols <= 0 || rows <= 0 {
					return
				}
				data, err := json.Marshal(execControlMsg{Type: "resize", Cols: cols, Rows: rows})
				if err != nil {
					return
				}
				writeMu.Lock()
				defer writeMu.Unlock()
				_ = conn.WriteMessage(websocket.TextMessage, data)
			}

			ctx, cancel := context.WithCancel(cmd.Context())
			defer cancel()

			if isTerminal {
				stopResize := watchTerminalResize(ctx, int(os.Stdin.Fd()), sendResize)
				defer stopResize()
			}

			// Stdin -> WebSocket
			go func() {
				buf := make([]byte, 4096)
				for {
					n, rerr := os.Stdin.Read(buf)
					if n > 0 {
						if werr := sendBinary(buf[:n]); werr != nil {
							return
						}
					}
					if rerr != nil {
						if !errors.Is(rerr, io.EOF) {
							cancel()
						}
						return
					}
				}
			}()

			// WebSocket -> Stdout
			for {
				msgType, payload, rerr := conn.ReadMessage()
				if rerr != nil {
					if websocket.IsCloseError(rerr, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
						return nil
					}
					return nil
				}
				if msgType == websocket.TextMessage && len(payload) > 0 && payload[0] == '{' {
					var ctrl execControlMsg
					if json.Unmarshal(payload, &ctrl) == nil {
						switch ctrl.Type {
						case "exit":
							if ctrl.Code != 0 {
								return fmt.Errorf("remote command exited with status %d", ctrl.Code)
							}
							return nil
						case "error":
							return errors.New(ctrl.Message)
						}
					}
				}
				if len(payload) > 0 {
					_, _ = os.Stdout.Write(payload)
				}
			}
		},
	}
	cmd.Flags().BoolVar(&noTTY, "no-tty", false, "Disable TTY allocation (useful when piping stdin/stdout)")
	return cmd
}
