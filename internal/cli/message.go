package cli

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// maxMessageRead bounds what is read from stdin; the server holds the real cap.
const maxMessageRead = 64 << 10

// Message is `admiral message <recipient> [<text…>]`, run inside a ship. AdmiralBot is the only recipient today.
func Message(args []string, std IO) error {
	fs := newFlags("message")
	port := fs.String("port", defaultPort(), "Admiral's port")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) == 0 {
		return usagef("%s", Usage("message"))
	}
	if rest[0] != "admiralbot" {
		return usagef("the only recipient is admiralbot, not %q", rest[0])
	}
	if os.Getenv("ADMIRAL_SHIP") == "" {
		return errors.New("admiral message runs inside a ship")
	}
	if os.Getenv("ADMIRAL_SCOUT") != "" {
		return errors.New("a scout can't send AdmiralBot a message")
	}
	words := rest[1:]
	if len(words) > 0 && words[0] == "--" {
		words = words[1:]
	}
	text := strings.Join(words, " ")
	if len(words) == 0 || len(words) == 1 && words[0] == "-" {
		b, err := io.ReadAll(io.LimitReader(std.In, maxMessageRead))
		if err != nil {
			return err
		}
		text = string(b)
	}
	dir, fleet, err := campaignHome()
	if err != nil {
		return err
	}
	if fleet == "" {
		return errors.New("Admiral can't tell which fleet this ship is in, so nothing was sent")
	}
	base, _, err := serverFor(*port, dir)
	if err != nil {
		return err
	}
	body := map[string]string{"ship": os.Getenv("ADMIRAL_SHIP"), "pane": sessionhost.CurrentPane(), "text": text}
	if _, err := sendJSON(http.MethodPost, base, "/api/chat/"+url.PathEscape(fleet)+"/ship-messages", body); err != nil {
		return err
	}
	fmt.Fprintf(std.Out, "Sent to AdmiralBot in the %s fleet's chat.\n", titleLine(fleet))
	return nil
}
