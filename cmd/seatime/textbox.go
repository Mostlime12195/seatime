package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"seatime/internal/client/config"
	"seatime/internal/client/daemon"
	"seatime/internal/client/localauth"
	"seatime/internal/client/textbox"
)

// cmdTextbox implements `seatime textbox`, which the daemon runs to read
// the message box of an AI tool that is an app (package textbox):
//
//	seatime textbox          read what the daemon asks for on stdin, write readings to stdout
//	seatime textbox --ask    let the system ask the person to allow SeaTime to read other apps
//	seatime textbox --test   read whatever app is in front for a while and say what could be read
func cmdTextbox(args []string) error {
	fs := newFlagSet("textbox")
	ask := fs.Bool("ask", false, "let the system ask for the permission")
	test := fs.Bool("test", false, "read the app in front for a while and print what could be read")
	seconds := fs.Int("seconds", 60, "with --test: for how long")
	wake := fs.Bool("wake", false, "with --test: ask an app that shows no text box to turn its screen-reader support on")
	fs.Parse(args)
	switch {
	case *test:
		textbox.Test(os.Stdout, time.Duration(min(max(*seconds, 5), 600))*time.Second, *wake, *ask)
		return nil
	case *ask:
		if textbox.Allow() {
			fmt.Println("allowed")
		} else {
			fmt.Println("not allowed yet")
		}
		return nil
	}
	return textbox.Serve(os.Stdin, os.Stdout)
}

// doctorApps is `seatime doctor --apps`: the one-run test of what SeaTime
// can read of AI apps' message boxes. The daemon runs it, so that what
// the system allows is what it allows the daemon; with no daemon it runs
// here, where the system's answer is about the terminal instead.
func doctorApps(args []string) error {
	fs := newFlagSet("doctor --apps")
	fs.Bool("apps", true, "")
	seconds := fs.Int("seconds", 60, "for how long to read")
	wake := fs.Bool("wake", false, "ask an app that shows no text box to turn its screen-reader support on")
	fs.Parse(args)
	cfg := config.Load()
	if _, alive := daemon.Ping(cfg); !alive {
		fmt.Println("(The SeaTime daemon is not running, so this runs in the terminal: the permission macOS checks is then the terminal's, not SeaTime's.)")
		fmt.Println()
		textbox.Test(os.Stdout, time.Duration(*seconds)*time.Second, *wake, false)
		return nil
	}
	secret, err := localauth.Secret()
	if err != nil {
		return err
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/seatime/textbox/test?seconds=%d", cfg.WakaPortOrDefault(), *seconds)
	if *wake {
		url += "&wake=1"
	}
	req, err := http.NewRequest(http.MethodPost, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := (&http.Client{Timeout: time.Duration(*seconds+60) * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the daemon answered %s (an older daemon? restart it: `seatime update` or log out and in)", resp.Status)
	}
	_, err = io.Copy(os.Stdout, resp.Body)
	return err
}
