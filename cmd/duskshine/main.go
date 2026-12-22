// duskshine: headless host/client. The desktop app wraps the same core.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/maplehugs/duskshine/core"
)

const usage = `usage:
  duskshine login [-name device] <server-url> <email>   (password from $DUSKSHINE_PASSWORD or prompt;
                                                         create the account first on the server's web page)
  duskshine host [-external-sunshine user:pass]
  duskshine list
  duskshine connect <device> [app]     (app defaults to the host's first one)
  duskshine forward <device>           (just expose it on loopback, for any Moonlight)
  duskshine logout
  duskshine version

state lives in $DUSKSHINE_DIR (default: %s)
`

func main() {
	log.SetFlags(0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir := core.Dir()
	if len(os.Args) < 2 { // double-clicked: guided login + device picker
		if err := interactive(ctx, dir); err != nil {
			fmt.Println("error:", err)
			fmt.Print("press Enter to close")
			stdin.ReadString('\n')
			os.Exit(1)
		}
		return
	}
	cmd, args := os.Args[1], os.Args[2:]
	if cmd == "version" || cmd == "--version" {
		fmt.Println("duskshine", core.Version)
		return
	}

	if cmd == "login" {
		fs := flag.NewFlagSet("login", flag.ExitOnError)
		host, _ := os.Hostname()
		name := fs.String("name", host, "this device's name")
		fs.Parse(args)
		if fs.NArg() != 2 {
			log.Fatalf(usage, dir)
		}
		server, email := strings.TrimRight(fs.Arg(0), "/"), fs.Arg(1)
		// an admin can hand out a pre-auth key instead of a password
		key, err := os.Getenv("DUSKSHINE_AUTHKEY"), error(nil)
		if key == "" {
			key, err = core.Enroll(ctx, server, email, password())
		}
		if err != nil {
			log.Fatal(err)
		}
		cfg := core.Config{Server: server, Email: email, Name: *name}
		n := core.NewNode(dir, server, *name, key)
		defer n.Close()
		if err := n.Up(ctx); err != nil {
			log.Fatal(err)
		}
		if err := core.SaveConfig(dir, cfg); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("logged in as %s, this device is %q\n", email, *name)
		return
	}

	cfg, err := core.LoadConfig(dir)
	if err != nil {
		log.Fatal("not logged in: run duskshine login first")
	}
	n := core.NewNode(dir, cfg.Server, cfg.Name, "")
	defer n.Close()
	upCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := n.Up(upCtx); err != nil {
		log.Fatal(err)
	}

	switch cmd {
	case "list":
		peers, err := n.Peers(ctx)
		if err != nil {
			log.Fatal(err)
		}
		for _, p := range peers {
			state := "offline"
			if p.Online {
				state = "online"
			}
			fmt.Printf("%-20s %-8s %-8s %s\n", p.Name, state, p.OS, p.IP)
		}
	case "host":
		fs := flag.NewFlagSet("host", flag.ExitOnError)
		ext := fs.String("external-sunshine", os.Getenv("DUSKSHINE_SUNSHINE_CREDS"), "use an already running Sunshine with these web UI credentials (user:pass, or $DUSKSHINE_SUNSHINE_CREDS)")
		fs.Parse(args)
		var sun *core.Sunshine
		if u, p, ok := strings.Cut(*ext, ":"); ok {
			sun = &core.Sunshine{User: u, Pass: p, Port: core.DefaultPort}
		} else if sun, err = core.StartSunshine(ctx, dir, cfg.Name, cfg.HostPrefs); err != nil {
			log.Fatal(err)
		}
		n.OnDisplay = func(id string) { // remember the monitor a client picked
			cfg.HostPrefs.Display = id
			core.SaveConfig(dir, cfg)
		}
		if err := n.Host(ctx, sun); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("hosting as %q, ctrl+c to stop\n", cfg.Name)
		<-ctx.Done()
		sun.Wait()
	case "connect":
		if len(args) < 1 {
			log.Fatalf(usage, dir)
		}
		app := ""
		if len(args) > 1 {
			app = args[1]
		}
		peer, err := n.FindPeer(ctx, args[0])
		if err != nil {
			log.Fatal(err)
		}
		if err := n.Connect(ctx, peer, app, cfg.Stream, nil); err != nil && ctx.Err() == nil {
			log.Fatal(err)
		}
	case "forward":
		if len(args) != 1 {
			log.Fatalf(usage, dir)
		}
		peer, err := n.FindPeer(ctx, args[0])
		if err != nil {
			log.Fatal(err)
		}
		base, err := n.HostPort(ctx, peer)
		if err != nil {
			log.Fatal(err)
		}
		lo, err := n.Forward(ctx, peer, base)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s is at %s, ctrl+c to stop\n", peer.Name, core.MoonlightAddr(lo, base))
		<-ctx.Done()
	case "logout":
		if err := n.Logout(ctx); err != nil {
			log.Fatal(err)
		}
		n.Close()
		if err := core.Forget(dir); err != nil {
			log.Fatal(err)
		}
		fmt.Println("logged out")
	default:
		log.Fatalf(usage, dir)
	}
}

func password() string {
	if p := os.Getenv("DUSKSHINE_PASSWORD"); p != "" {
		return p
	}
	fmt.Fprint(os.Stderr, "password: ")
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, _ := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(b)
	}
	return ask("")
}

var stdin = bufio.NewReader(os.Stdin)

func ask(prompt string) string {
	fmt.Print(prompt)
	s, _ := stdin.ReadString('\n')
	return strings.TrimSpace(s)
}

// interactive is what a double-click gets: log in once, then pick a device and stream.
func interactive(ctx context.Context, dir string) error {
	fmt.Println("duskshine")
	cfg, err := core.LoadConfig(dir)
	var key string
	if err != nil {
		cfg.Server = core.DefaultServer
		if s := ask("server [" + core.DefaultServer + "]: "); s != "" {
			cfg.Server = strings.TrimRight(s, "/")
		}
		fmt.Println("no account yet? create one at " + cfg.Server)
		cfg.Email = ask("email: ")
		cfg.Name, _ = os.Hostname()
		if key, err = core.Enroll(ctx, cfg.Server, cfg.Email, password()); err != nil {
			return err
		}
	}
	fmt.Println("connecting...")
	n := core.NewNode(dir, cfg.Server, cfg.Name, key)
	defer n.Close()
	upCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := n.Up(upCtx); err != nil {
		return err
	}
	if key != "" {
		if err := core.SaveConfig(dir, cfg); err != nil {
			return err
		}
	}
	for {
		peers, err := n.Peers(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("\n%s on %s\n", cfg.Email, cfg.Name)
		for i, p := range peers {
			state := "offline"
			if p.Online {
				state = "online"
			}
			fmt.Printf("  %d) %-24s %s\n", i+1, p.Name, state)
		}
		if len(peers) == 0 {
			fmt.Println("  (no other devices yet: run `duskshine host` on the PC you want to reach)")
		}
		c := ask("\nnumber to connect, Enter to refresh, q to quit: ")
		if c == "q" {
			return nil
		}
		var i int
		if _, err := fmt.Sscan(c, &i); err != nil || i < 1 || i > len(peers) {
			continue
		}
		fmt.Printf("connecting to %s...\n", peers[i-1].Name)
		if err := n.Connect(ctx, peers[i-1], "", cfg.Stream, nil); err != nil {
			fmt.Println("error:", err)
		}
	}
}
