// Command slash is a Go plugin backend providing a few slash commands.
// Build: go run ./scripts/build-plugins
package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"math/big"
	"strconv"
	"strings"

	"github.com/hearth-project/hearth/pkg/sdk"
)

func main() {
	if err := sdk.Serve(handle); err != nil {
		log.Fatal(err)
	}
}

func handle(host *sdk.Host, method string, params json.RawMessage) (any, error) {
	if method != "command.run" {
		return nil, fmt.Errorf("unknown method %q", method)
	}
	var c sdk.CommandCall
	if err := json.Unmarshal(params, &c); err != nil {
		return nil, err
	}
	var (
		text string
		err  error
	)
	switch c.Command {
	case "roll":
		text, err = roll(c.Args)
	case "reverse":
		r := []rune(c.Args)
		for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
			r[i], r[j] = r[j], r[i]
		}
		text = string(r)
	case "uuid":
		text = uuid()
	case "stats":
		text, err = stats(host)
	default:
		err = fmt.Errorf("unknown command %q", c.Command)
	}
	if err != nil {
		return nil, err
	}
	return sdk.CommandResult{Text: text}, nil
}

func roll(args string) (string, error) {
	n, sides := 1, 6
	if args = strings.TrimSpace(args); args != "" {
		a, b, ok := strings.Cut(strings.ToLower(args), "d")
		if !ok {
			return "", fmt.Errorf("usage: /roll 2d6")
		}
		var err1, err2 error
		if a != "" {
			n, err1 = strconv.Atoi(a)
		}
		sides, err2 = strconv.Atoi(b)
		if err1 != nil || err2 != nil || n < 1 || n > 100 || sides < 2 || sides > 1000 {
			return "", fmt.Errorf("usage: /roll 2d6 (1-100 dice, 2-1000 sides)")
		}
	}
	total, rolls := 0, make([]string, n)
	for i := range rolls {
		v, _ := rand.Int(rand.Reader, big.NewInt(int64(sides)))
		r := int(v.Int64()) + 1
		total += r
		rolls[i] = strconv.Itoa(r)
	}
	return fmt.Sprintf("🎲 %dd%d → %s = %d", n, sides, strings.Join(rolls, " + "), total), nil
}

func uuid() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func stats(host *sdk.Host) (string, error) {
	var sessions []struct {
		Count int `json:"count"`
	}
	if err := host.Call("sessions.list", nil, &sessions); err != nil {
		return "", err
	}
	msgs := 0
	for _, s := range sessions {
		msgs += s.Count
	}
	return fmt.Sprintf("%d chats, %d messages in total.", len(sessions), msgs), nil
}
