package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/mdp/qrterminal"
	"go.mau.fi/whatsmeow"
)

// bridgeOptions are the command-line switches; everything else is configured through the environment.
type bridgeOptions struct {
	pairPhone string
	logout    bool
}

func parseBridgeOptions(args []string) (bridgeOptions, error) {
	fs := flag.NewFlagSet("whatsapp-bridge", flag.ContinueOnError)
	var o bridgeOptions
	fs.StringVar(&o.pairPhone, "pair-phone", os.Getenv("WHATSAPP_PAIR_PHONE"),
		"link with a code typed on the phone instead of scanning a QR code: the phone number in international format (also WHATSAPP_PAIR_PHONE)")
	fs.BoolVar(&o.logout, "logout", false,
		"unlink this bridge from WhatsApp, remove the session from store/whatsapp.db and exit; stop the running bridge first")
	return o, fs.Parse(args)
}

// pairingPrompt decides, for each QR event of one QR cycle, what the terminal shows. With a phone
// number the first event asks for a pairing code (it needs the live login socket that event marks)
// and later QR codes stay hidden; if the request fails, the terminal falls back to QR codes.
type pairingPrompt struct {
	phone     string
	request   func(phone string) (string, error)
	codeShown bool
}

func (p *pairingPrompt) onQR() (code string, showQR bool, err error) {
	if p.codeShown {
		return "", false, nil
	}
	if p.phone == "" {
		return "", true, nil
	}
	code, err = p.request(p.phone)
	if err != nil {
		p.phone = ""
		return "", true, err
	}
	p.codeShown = code != "" // "" means the panel is asking: look again at the next QR event
	return code, false, nil
}

// show prints the QR event's outcome. The request error itself is never printed (see logCodeFailure).
func (p *pairingPrompt) show(qr string, isTerminal func() bool) {
	code, showQR, err := p.onQR()
	if err != nil {
		logCodeFailure(err)
		fmt.Println("No pairing code this time; use the QR code, in the terminal or on /status.")
	}
	if code != "" {
		fmt.Printf("\nPairing code: %s\nOn the phone: WhatsApp → Linked devices → Link a device → Link with phone number instead.\n", code)
	}
	if showQR {
		printTerminalQR(qr, isTerminal)
	}
}

// terminalCode asks for the -pair-phone code. WhatsApp keeps only the newest code of a login
// socket, so a request from the panel wins: while it runs or its code lives, this returns "".
func (pr *pairing) terminalCode(c interface {
	PairPhone(ctx context.Context, phone string, showPushNotification bool, clientType whatsmeow.PairClientType, clientDisplayName string) (string, error)
}, phone string) (string, error) {
	pr.mu.Lock()
	if pr.busy || pr.cur != nil && pr.cur.code != "" {
		pr.mu.Unlock()
		return "", nil
	}
	pr.busy = true
	pr.mu.Unlock()
	defer func() { pr.mu.Lock(); pr.busy = false; pr.mu.Unlock() }()
	ctx, cancel := context.WithTimeout(context.Background(), codeTimeout)
	defer cancel()
	return c.PairPhone(ctx, phone, true, whatsmeow.PairClientChrome, codeDisplayAs)
}

type logoutClient interface {
	IsPaired() bool
	Connect() error
	WaitForConnection(time.Duration) bool
	Logout(context.Context) error
}

var errLogoutOffline = errors.New("could not reach WhatsApp to unlink this device")

// logoutBridge unlinks the device on the phone's side too, which deleting store/whatsapp.db alone
// does not: the phone would keep listing a dead linked device.
func logoutBridge(c logoutClient) (bool, error) {
	if !c.IsPaired() {
		return false, nil
	}
	if err := c.Connect(); err != nil {
		return false, err
	}
	if !c.WaitForConnection(30 * time.Second) {
		return false, errLogoutOffline
	}
	return true, c.Logout(context.Background())
}

func stdoutIsTerminal() bool {
	return isatty.IsTerminal(os.Stdout.Fd())
}

func printTerminalQR(code string, isTerminal func() bool) {
	if !isTerminal() {
		return
	}
	fmt.Println("\nScan this QR code with your WhatsApp app:")
	qrterminal.GenerateHalfBlock(code, qrterminal.L, os.Stdout)
}
