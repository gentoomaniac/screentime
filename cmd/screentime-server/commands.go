package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/term"

	"github.com/gentoomaniac/screentime/pkg/api/screentime/v1/screentimev1connect"
	"github.com/gentoomaniac/screentime/pkg/server"
	"github.com/gentoomaniac/screentime/pkg/store"
)

// These commands, except serve and set-password, stand in for the web page until it exists.

// DataConfig is where the server keeps its database and its self-signed certificate.
type DataConfig struct {
	DataDir string `env:"SCREENTIME_DATA_DIR" default:"/var/lib/screentime-server" help:"Directory for the database and the self-signed certificate."`
}

// TLSConfig picks the server certificate: a configured pair, or else a self-signed one.
type TLSConfig struct {
	TLSCert string   `env:"SCREENTIME_TLS_CERT" type:"existingfile" help:"Certificate file; with --tls-key it replaces the self-signed certificate."`
	TLSKey  string   `env:"SCREENTIME_TLS_KEY" type:"existingfile" help:"Private key file of --tls-cert."`
	TLSName []string `env:"SCREENTIME_TLS_NAME" help:"Extra host names or IP addresses for the self-signed certificate; the machine's host name is always included."`
}

func (t TLSConfig) certificate(dataDir string) (tls.Certificate, error) {
	return server.ServerCertificate(t.TLSCert, t.TLSKey, dataDir, t.TLSName, time.Now())
}

func (d DataConfig) openStore() (*store.Store, error) {
	if err := os.MkdirAll(d.DataDir, 0o700); err != nil {
		return nil, err
	}
	return store.Open(filepath.Join(d.DataDir, "screentime.db"))
}

type ServeCmd struct {
	TLSConfig

	Listen   string `env:"SCREENTIME_LISTEN" default:":8443" help:"Address to listen on."`
	TimeZone string `env:"SCREENTIME_TIME_ZONE" help:"IANA time zone of the rules, e.g. Europe/Berlin. Default: the machine's."`
	// The push services may show this to whoever runs the server, if its notifications cause trouble.
	PushContact    string   `env:"SCREENTIME_PUSH_CONTACT" default:"https://github.com/gentoomaniac/screentime" help:"Contact the push services may use: an https URL or an e-mail address."`
	TrustedProxies []string `env:"SCREENTIME_TRUSTED_PROXIES" help:"Addresses or CIDR ranges of reverse proxies in front of the server, e.g. 172.16.0.0/12. Their X-Forwarded-For header names the client of a login, for the rate limit. Default: none, the connection's address is used."`
}

func (c *ServeCmd) Run(data *DataConfig) error {
	location, err := server.LoadLocation(c.TimeZone)
	if err != nil {
		return err
	}
	trustedProxies, err := server.ParseTrustedProxies(c.TrustedProxies)
	if err != nil {
		return err
	}
	db, err := data.openStore()
	if err != nil {
		return err
	}
	defer db.Close()
	cert, err := c.certificate(data.DataDir)
	if err != nil {
		return err
	}
	log.Info().Str("fingerprint", server.Fingerprint(cert)).Msg("certificate")
	vapidKeys, err := server.LoadVAPIDKeys(data.DataDir)
	if err != nil {
		return err
	}
	pusher := server.NewPusher(db, vapidKeys, c.PushContact)

	mux := http.NewServeMux()
	mux.Handle(screentimev1connect.NewClientServiceHandler(&server.ClientService{Store: db, Location: location, Now: time.Now, Pusher: pusher}))
	server.NewWeb(db, location, time.Now, server.Fingerprint(cert), pusher, trustedProxies).Register(mux)
	httpServer := &http.Server{
		Addr:              c.Listen,
		Handler:           mux,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 10 * time.Second,
		// Polls and forms are small: a request that takes longer to arrive is dropped, so slow
		// clients can't keep connections open.
		ReadTimeout: 30 * time.Second,
		IdleTimeout: 2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go server.RunPruner(ctx, db, location, time.Now)
	go pusher.Run(ctx)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}()

	log.Info().Str("listen", c.Listen).Str("time_zone", location.String()).Msg("serving")
	if err := httpServer.ListenAndServeTLS("", ""); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

type SetPasswordCmd struct {
	Stdin bool `help:"Read the password from standard input instead of asking twice on the terminal."`
}

const minPasswordLength = 8

func (c *SetPasswordCmd) Run(data *DataConfig) error {
	password, err := c.readPassword()
	if err != nil {
		return err
	}
	if len(password) < minPasswordLength {
		return fmt.Errorf("the password must have at least %d characters", minPasswordLength)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err // bcrypt refuses passwords over 72 bytes
	}
	db, err := data.openStore()
	if err != nil {
		return err
	}
	defer db.Close()
	return db.InTx(context.Background(), func(tx *store.Tx) error { return tx.SetPasswordHash(string(hash)) })
}

func (c *SetPasswordCmd) readPassword() (string, error) {
	if c.Stdin {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", fmt.Errorf("read the password from standard input: %w", err)
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	var passwords [2]string
	for i, prompt := range []string{"New password: ", "Again: "} {
		fmt.Fprint(os.Stderr, prompt)
		typed, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", fmt.Errorf("read the password (use --stdin when there is no terminal): %w", err)
		}
		passwords[i] = string(typed)
	}
	if passwords[0] != passwords[1] {
		return "", errors.New("the two passwords differ")
	}
	return passwords[0], nil
}

type AddComputerCmd struct {
	TLSConfig

	Name string `arg:"" help:"Name of the computer."`
}

func (c *AddComputerCmd) Run(data *DataConfig) error {
	db, err := data.openStore()
	if err != nil {
		return err
	}
	defer db.Close()
	// Made here if missing, so the fingerprint shown is the one the server will serve.
	cert, err := c.certificate(data.DataDir)
	if err != nil {
		return err
	}

	var token string
	err = db.InTx(context.Background(), func(tx *store.Tx) error {
		_, token, err = tx.AddComputer(c.Name)
		return err
	})
	if err != nil {
		return err
	}
	fmt.Printf("token (shown only now): %s\ncertificate fingerprint: %s\n", token, server.Fingerprint(cert))
	return nil
}

type AddChildCmd struct {
	Name string `arg:"" help:"Name of the child."`
}

func (c *AddChildCmd) Run(data *DataConfig) error {
	db, err := data.openStore()
	if err != nil {
		return err
	}
	defer db.Close()
	return db.InTx(context.Background(), func(tx *store.Tx) error {
		_, err := tx.AddChild(c.Name)
		return err
	})
}

type LinkLoginCmd struct {
	Child     string `arg:"" help:"Name of the child."`
	Computer  string `arg:"" help:"Name of the computer."`
	UID       uint32 `arg:"" help:"Numeric user id of the login on the computer."`
	OwnBudget *int   `help:"Minutes every weekday, for a login with a budget of its own instead of the child's shared one."`
}

func (c *LinkLoginCmd) Run(data *DataConfig) error {
	var ownBudget []int
	if c.OwnBudget != nil {
		ownBudget = []int{*c.OwnBudget, *c.OwnBudget, *c.OwnBudget, *c.OwnBudget, *c.OwnBudget, *c.OwnBudget, *c.OwnBudget}
	}
	db, err := data.openStore()
	if err != nil {
		return err
	}
	defer db.Close()
	return db.InTx(context.Background(), func(tx *store.Tx) error {
		_, err := tx.LinkLogin(c.Child, c.Computer, c.UID, ownBudget)
		return err
	})
}

type ListCmd struct{}

func (c *ListCmd) Run(data *DataConfig) error {
	db, err := data.openStore()
	if err != nil {
		return err
	}
	defer db.Close()
	return db.InTx(context.Background(), func(tx *store.Tx) error {
		children, err := tx.Children()
		if err != nil {
			return err
		}
		computers, err := tx.Computers()
		if err != nil {
			return err
		}
		logins, err := tx.Logins()
		if err != nil {
			return err
		}
		childNames := map[int64]string{}
		fmt.Println("children:")
		for _, child := range children {
			childNames[child.ID] = child.Name
			fmt.Printf("  %s: reset %02d:%02d, budget %v, warn %v, grace %d\n", child.Name,
				child.Rules.ResetMinute/60, child.Rules.ResetMinute%60, child.Rules.BudgetMinutes,
				child.WarningMinutes, child.GraceMinutes)
		}
		computerNames := map[int64]string{}
		fmt.Println("computers:")
		for _, computer := range computers {
			computerNames[computer.ID] = computer.Name
			fmt.Printf("  %s\n", computer.Name)
		}
		fmt.Println("logins:")
		for _, login := range logins {
			fmt.Printf("  %s uid %d -> %s, own budget %v, admin %v, last seen %v\n", computerNames[login.ComputerID],
				login.UID, childNames[login.ChildID], login.OwnBudget, login.IsAdmin, login.LastSeen)
		}
		return nil
	})
}
