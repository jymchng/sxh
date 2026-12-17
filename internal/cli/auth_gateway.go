package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/gatewayidp"
)

// Company sign-in through device management (Claude Code 2.1.347,
// inferenceIdpOidc): when the managed settings name an identity provider
// and a gateway, `sxh auth login` signs in there and stores the token the
// daemon sends to the gateway; `sxh auth logout` removes it. Without
// them, sxh has no account sign-in (noSignIn).

// gatewaySignIn reads the managed configuration (nil: none); tests
// replace it.
var gatewaySignIn = func() *config.GatewaySignIn {
	src, err := config.RuntimeSources("")
	if err != nil {
		return nil
	}
	return config.GatewaySignInFrom(src)
}

// openBrowser starts the system's opener; tests replace it.
var openBrowser = func(target string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, target)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// gatewayLoginTimeout bounds the wait for the identity provider.
var gatewayLoginTimeout = 5 * time.Minute

func authLoginRun(p *cmdline.Parsed) int {
	g := gatewaySignIn()
	if g == nil {
		fmt.Fprintf(os.Stderr, "sxh auth login: %s\n", noSignIn)
		return 1
	}
	return report(os.Stderr, gatewayLogin(context.Background(), os.Stdout, g))
}

func authLogoutRun(p *cmdline.Parsed) int {
	g := gatewaySignIn()
	if g == nil {
		fmt.Fprintf(os.Stderr, "sxh auth logout: %s\n", noSignIn)
		return 1
	}
	removed, err := keyStore().Delete(context.Background(), gatewayidp.StoreName)
	if err != nil {
		return report(os.Stderr, err)
	}
	if removed {
		fmt.Fprintln(os.Stdout, "Signed out of "+g.BaseURL+".")
	} else {
		fmt.Fprintln(os.Stdout, "Not signed in to "+g.BaseURL+".")
	}
	return 0
}

func gatewayLogin(ctx context.Context, w io.Writer, g *config.GatewaySignIn) error {
	if g.Err != "" {
		return errors.New(g.Err)
	}
	ctx, cancel := context.WithTimeout(ctx, gatewayLoginTimeout)
	defer cancel()
	s, err := gatewayidp.Start(ctx, nil, g.IdP)
	if err != nil {
		return err
	}
	defer s.Close()
	fmt.Fprintf(w, "Sign in to %s through your identity provider.\n", g.BaseURL)
	if openBrowser(s.AuthURL()) != nil {
		fmt.Fprintln(w, "Open this address in a browser:")
	} else {
		fmt.Fprintln(w, "If the browser didn't open, open this address:")
	}
	fmt.Fprintln(w, s.AuthURL())
	fmt.Fprintf(w, "If the sign-in page says the redirect address isn't registered, ask your administrator to add the address ending in %s at your organization's identity provider.\n", gatewayidp.CallbackPath)
	tok, err := s.Wait(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("the sign-in timed out: run `sxh auth login` again")
	}
	if err != nil {
		return err
	}
	tok.Gateway = g.BaseURL
	if _, _, err := keyStore().Set(ctx, gatewayidp.StoreName, tok.Encode(), g.BaseURL); err != nil {
		return fmt.Errorf("could not store the sign-in: %w", err)
	}
	fmt.Fprintln(w, "Signed in to "+g.BaseURL+".")
	return nil
}
