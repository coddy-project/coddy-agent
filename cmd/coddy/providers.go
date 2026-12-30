package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
	"github.com/EvilFreelancer/coddy-agent/internal/providerlogin"
)

// neuralDeepLogoutTimeout bounds the best-effort server-side key revoke.
const neuralDeepLogoutTimeout = 15 * time.Second

// runProviders implements `coddy providers list|login|logout`: one place to
// see every configured LLM backend with its active credential source, and to
// sign in to providers that support browser login (neuraldeep, codex, devin) without
// pasting keys by hand. Credentials land in the same files the HTTP surface
// and the SPA use ($CODDY_HOME/providers/<name>/*-auth.json).
func runProviders(args []string) error {
	// A help flag where the verb stands names this command's usage
	// (`coddy help providers`); one after a verb is read by that verb's flag
	// set, whose definitions are the screen `providers login --help` prints.
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Println(providersUsage())
		return nil
	}
	if len(args) == 0 {
		return providersUsageErr()
	}
	sub := args[0]
	rest := args[1:]
	var name string
	if sub == "login" || sub == "logout" {
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			name, rest = rest[0], rest[1:]
		} else if !wantsHelp(rest) {
			// A name is what login and logout act on; a help flag without one
			// still prints the flag definitions below.
			return providersUsageErr()
		}
	} else if sub != "list" {
		return providersUsageErr()
	}

	fs := flag.NewFlagSet("providers", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	home := fs.String("home", "", "override CODDY_HOME")
	device := fs.Bool("device", false, "neuraldeep/opencode: the device flow, which is the default (accepted for compatibility)")
	browser := fs.Bool("browser", false, "neuraldeep: sign in through a loopback browser callback instead of the device flow")
	noConfig := fs.Bool("no-config", false, "login: do not add the provider and its models to config.yaml after login")
	devinCLI := fs.Bool("devin-cli", false, "devin: use the login `devin auth login` already holds instead of a browser sign-in")
	apiKey := fs.String("api-key", "", "opencode: service account key (- reads a secret prompt or stdin); without it, sign in an account by device code")
	apiBase := fs.String("api-base", "", "neuraldeep: API endpoint to sign in against, one of "+strings.Join(llm.NeuralDeepAPIBases(), ", ")+" (default: the provider's api_base, else the first); opencode: the gateway written into the row, one of "+strings.Join(llm.OpenCodeAPIBases(), ", ")+" (default: the row's api_base, else Go)")
	providerType := fs.String("type", "", "login: type of a provider config.yaml does not list yet (neuraldeep, opencode, codex, devin or kimi), so another profile of a type is created by signing it in")
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	cfg, err := config.LoadFromCLI(config.CLIPaths{Home: *home})
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	switch sub {
	case "list":
		for _, line := range providersListLines(cfg) {
			fmt.Println(line)
		}
		return nil
	case "login":
		return providersLogin(cfg, name, *providerType, *device, *browser, *devinCLI, *noConfig, *apiBase, *apiKey)
	case "logout":
		return providersLogout(cfg, name)
	default:
		return providersUsageErr()
	}
}

// providersUsage is the one usage line of `coddy providers`.
func providersUsage() string {
	return fmt.Sprintf("usage: %s providers list | login <name> [--type neuraldeep|opencode|codex|devin|kimi] [--browser] [--devin-cli] [--api-key KEY] [--no-config] [--api-base URL] | logout <name> [--home DIR]", os.Args[0])
}

func providersUsageErr() error {
	return fmt.Errorf("%s", providersUsage())
}

// resolveLoginProvider picks the provider entry for login/logout
// (providerlogin.Resolve) and words a refusal in terms of this command's
// flags.
func resolveLoginProvider(cfg *config.Config, name, providerType string) (*config.ProviderConfig, error) {
	prov, err := providerlogin.Resolve(cfg, name, providerType)
	var notConfigured *providerlogin.NotConfiguredError
	var unsupported *providerlogin.UnsupportedTypeError
	switch {
	case errors.As(err, &notConfigured):
		return nil, fmt.Errorf("provider %q is not in config.yaml; add it first, pass --type neuraldeep|opencode|codex|devin|kimi, or use the conventional names \"neuraldeep\" / \"opencode\" / \"codex\" / \"devin\" / \"kimi\"", name)
	case errors.As(err, &unsupported):
		return nil, fmt.Errorf("--type %q: sign-in exists only for neuraldeep, opencode, codex, devin and kimi; other types authenticate with api_key", providerType)
	}
	return prov, err
}

func providersLogin(cfg *config.Config, name, providerType string, device, browser, devinCLI, noConfig bool, apiBase, apiKey string) error {
	if device && browser {
		return errors.New("providers login: --device and --browser ask for different flows; pass at most one")
	}
	prov, err := resolveLoginProvider(cfg, name, providerType)
	if err != nil {
		return err
	}
	if devinCLI && prov.Type != "devin" {
		return fmt.Errorf("providers login: --devin-cli applies to devin providers only, %q has type %q", prov.Name, prov.Type)
	}
	if apiKey != "" && prov.Type != "opencode" {
		return fmt.Errorf("providers login: --api-key applies to opencode providers only, %q has type %q", prov.Name, prov.Type)
	}
	if browser && prov.Type != "neuraldeep" {
		return fmt.Errorf("providers login: --browser applies to neuraldeep providers only, %q has type %q", prov.Name, prov.Type)
	}
	switch prov.Type {
	case "kimi":
		if noConfig && !config.ValidKimiIdentity(prov.KimiIdentity) {
			return errors.New("providers login: --no-config requires a saved Kimi identity")
		}
		row, err := providerlogin.EnsureKimiIdentity(cfg, *prov)
		if err != nil {
			return err
		}
		prov = &row
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		login, err := providerlogin.StartKimiLogin(ctx, cfg.Paths.Home, *prov)
		if err != nil {
			return err
		}
		fmt.Printf("Open %s\nand confirm the code %s\n", login.Device.URL, login.Device.UserCode)
		if localBrowserAvailableFn() {
			_ = openBrowserFn(login.Device.URL)
		}
		if err := login.Wait(ctx); err != nil {
			return err
		}
		fmt.Println("Signed in. Kimi credential stored by Coddy.")
		if !noConfig {
			added, err := providerlogin.ApplyKimiLoginCatalog(ctx, cfg, *prov)
			if err != nil {
				return fmt.Errorf("kimi credential stored, but catalog setup failed: %w", err)
			}
			if len(added) == 0 {
				fmt.Println("config.yaml already lists the advertised Kimi models.")
			} else {
				fmt.Printf("Updated %s: %s\n", cfg.Paths.ConfigPath, strings.Join(added, ", "))
			}
		}
		return nil
	case "devin":
		return devinLogin(cfg, prov, devinCLI, noConfig)
	case "codex":
		authPath := config.CodexAuthPath(cfg.Paths.Home, prov.Name)
		if authPath == "" {
			return fmt.Errorf("providers: could not resolve the credential path for provider %q", prov.Name)
		}
		return codexLogin(cfg, prov, prov.Name, authPath, noConfig)
	case "neuraldeep":
		return neuralDeepLogin(cfg, prov, browser, noConfig, apiBase)
	case "opencode":
		return opencodeLogin(cfg, prov, apiKey, noConfig, apiBase)
	case "acp":
		return fmt.Errorf("provider %q has type acp: its agent signs in on its own (claude login, codex login, opencode auth login, ...), or through acp.auth_method", prov.Name)
	default:
		return fmt.Errorf("provider %q has type %q: it authenticates with api_key (or the %s env var), sign-in exists only for neuraldeep, opencode, codex and devin",
			prov.Name, prov.Type, config.ProviderAPIKeyEnvVarName(prov.Name))
	}
}

// neuralDeepLogin signs in to the hub. The device flow is the default: the
// loopback callback only completes when a browser can reach this process's own
// 127.0.0.1, which is false for every machine reached over SSH, in a container,
// or in CI - and that failure is silent, a browser page that never comes back.
// The device flow costs one confirmation click and works from any browser, so
// --browser is the opt-in rather than the other way round (Codex sign-in has
// been device-only from the start for the same reason).
func neuralDeepLogin(cfg *config.Config, prov *config.ProviderConfig, browser, noConfig bool, apiBase string) error {
	// The endpoint decides which hub mints the key, so it has to be settled
	// before the flow starts: --api-base wins, then the provider row, then the
	// default deployment. A fresh install outside Russia has no row yet.
	endpoint, err := providerlogin.NeuralDeepAPIBase(apiBase, prov.APIBase)
	if err != nil {
		return err
	}
	authPath := config.NeuralDeepAuthPath(cfg.Paths.Home, prov.Name)
	if authPath == "" {
		return fmt.Errorf("providers: could not resolve the credential path for provider %q", prov.Name)
	}
	client, err := llm.HTTPClientForProviderProxy(prov.Proxy)
	if err != nil {
		return err
	}
	// Ctrl-C must abandon the wait without leaving a half-written credential.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	hub := llm.NeuralDeepHubFor(endpoint)
	var key string
	if browser {
		key, err = llm.NeuralDeepSignIn(ctx, hub, client, authPath, func(p llm.NeuralDeepLoginPrompt) {
			fmt.Printf("Open %s\n", p.AuthURL)
			fmt.Println("The page comes back to this machine, so open it in a browser running here.")
			fmt.Println("Waiting for the browser sign-in to finish...")
			// Best-effort: the printed URL is the contract, a browser is a bonus.
			_ = openBrowserFn(p.AuthURL)
		})
	} else {
		// No terminal check here on purpose: `ssh host 'coddy providers login
		// neuraldeep'` has no pty, and its output still reaches the person who
		// typed it. Refusing there would close the door on the very setup this
		// flow exists for; a login nobody answers ends on the hub's own
		// fifteen-minute deadline, and Ctrl-C ends it sooner.
		key, err = llm.NeuralDeepDeviceSignIn(ctx, hub, client, authPath, llm.NeuralDeepDeviceLabel(prov.Name), func(l llm.NeuralDeepDeviceLogin) {
			fmt.Printf("Open %s\n", l.VerificationTarget())
			fmt.Printf("and confirm the code %s\n", l.UserCode)
			fmt.Println("Any browser will do, including one on your phone; the page asks you to sign in first.")
			fmt.Println("Only continue in the browser if you started this login yourself.")
			fmt.Println("Waiting for confirmation...")
			// Opening a browser here is a convenience for a desktop; on a
			// machine reached over SSH there is nothing to open, and the
			// printed URL is what the user carries to their own browser.
			if localBrowserAvailableFn() {
				_ = openBrowserFn(l.VerificationTarget())
			}
		})
	}
	if err != nil {
		return fmt.Errorf("neuraldeep login: %w", err)
	}
	fmt.Printf("Signed in. Credential stored at %s\n", authPath)

	if who, whoErr := llm.FetchNeuralDeepWhoami(ctx, hub, key, client); whoErr == nil {
		display := who.Name
		if display == "" {
			display = who.Email
		}
		fmt.Printf("Logged in as %s (tier %s)\n", display, who.Tier)
	}

	if noConfig {
		return nil
	}
	if err := neuralDeepWriteConfig(ctx, cfg, prov.Name, hub, endpoint, key, client); err != nil {
		// The login itself succeeded; a config write problem must not read as
		// a failed sign-in.
		fmt.Fprintf(os.Stderr, "note: could not update config.yaml: %v\n", err)
	}
	return nil
}

// neuralDeepWriteConfig reports what ApplyNeuralDeepLoginToConfig added.
func neuralDeepWriteConfig(ctx context.Context, cfg *config.Config, name, hub, apiBase, key string, client *http.Client) error {
	added, err := llm.ApplyNeuralDeepLoginToConfig(ctx, cfg, name, hub, apiBase, key, client)
	if err != nil {
		return err
	}
	if len(added) == 0 {
		fmt.Println("config.yaml already lists this provider and its models.")
	} else {
		fmt.Printf("Updated %s: %s\n", cfg.Paths.ConfigPath, strings.Join(added, ", "))
		fmt.Println("A running `coddy serve` server keeps its loaded config; restart it (or edit settings in the UI) to pick the changes up.")
	}
	moveAgentModelAfterLogin(cfg, name)
	return nil
}

// moveAgentModelAfterLogin moves agent.model to the provider just signed in
// when the model it names runs on a provider that cannot answer - the
// example config's openai row with its key unset - and says so. A failure is
// a note: the sign-in and the catalog are in place either way.
func moveAgentModelAfterLogin(cfg *config.Config, name string) {
	from, to, err := providerlogin.RepointAgentModel(cfg.Paths, name)
	switch {
	case err != nil:
		fmt.Fprintf(os.Stderr, "note: could not move agent.model to provider %q: %v\n", name, err)
	case to != "":
		fmt.Printf("agent.model was %s, whose provider cannot answer; it is %s now.\n", from, to)
	}
}

func providersLogout(cfg *config.Config, name string) error {
	prov, err := resolveLoginProvider(cfg, name, "")
	if err != nil {
		return err
	}
	switch prov.Type {
	case "kimi":
		dir := config.KimiIdentityDir(cfg.Paths.Home, prov.KimiIdentity)
		if dir == "" {
			return errors.New("providers logout: no managed Kimi identity")
		}
		store := llm.NewKimiCredentialStore(dir)
		if err := store.Remove(prov.Region); err != nil {
			return fmt.Errorf("providers logout: %w", err)
		}
		fmt.Printf("Removed the Coddy-managed Kimi credential for provider %q.\n", prov.Name)
		if src := explicitKeySource(prov); src != "" {
			fmt.Printf("The configured %s remains active and will be used.\n", src)
		} else if providerlogin.KimiSource(cfg, prov) == "cli" {
			fmt.Println("The Kimi CLI login remains active and will be used.")
		}
		return nil
	case "devin":
		return devinLogout(cfg, prov)
	case "opencode":
		return opencodeLogout(cfg, prov)
	case "codex":
		authPath := config.CodexAuthPath(cfg.Paths.Home, prov.Name)
		if err := llm.RemoveCodexAuth(authPath); err != nil {
			return fmt.Errorf("providers logout: %w", err)
		}
		fmt.Printf("Removed the Coddy-managed Codex credential for provider %q.\n", prov.Name)
		if cfg.ProviderMayUseCLILogin(prov.Name, "codex") && llm.CodexCLILoginPresent() {
			fmt.Printf("The Codex CLI login at %s stays and the provider keeps using it; run `codex logout` to end that one.\n", llm.CodexCLIAuthPath())
		}
		return nil
	case "neuraldeep":
		authPath := config.NeuralDeepAuthPath(cfg.Paths.Home, prov.Name)
		key, loadErr := llm.LoadNeuralDeepKey(authPath)
		if loadErr == nil && key != "" {
			ctx, cancel := context.WithTimeout(context.Background(), neuralDeepLogoutTimeout)
			defer cancel()
			st, _ := llm.InspectNeuralDeepAuth(authPath)
			hub := st.Hub
			if hub == "" {
				hub = llm.NeuralDeepHubFor(prov.APIBase)
			}
			// The revoke goes the row's own way or not at all: a default
			// client would take the route the row's proxy setting ruled out.
			client, revokeErr := llm.HTTPClientForProviderProxy(prov.Proxy)
			if revokeErr == nil {
				revokeErr = llm.RevokeNeuralDeepKey(ctx, hub, key, client)
			}
			if revokeErr != nil {
				fmt.Fprintf(os.Stderr, "note: could not revoke the key on the hub (%v); revoke it in the dashboard: %s/app\n", revokeErr, hub)
			} else {
				fmt.Println("Revoked the key on the NeuralDeep hub.")
			}
		}
		if err := llm.RemoveNeuralDeepAuth(authPath); err != nil {
			return fmt.Errorf("providers logout: %w", err)
		}
		fmt.Printf("Removed the NeuralDeep credential for provider %q.\n", prov.Name)
		return nil
	default:
		return fmt.Errorf("provider %q has type %q: nothing to log out of (api_key lives in config.yaml)", prov.Name, prov.Type)
	}
}

// providersListLines renders one line per configured provider with the
// credential source requests will actually use. Keys are never printed raw.
func providersListLines(cfg *config.Config) []string {
	if len(cfg.Providers) == 0 {
		return []string{"no providers configured; run `" + os.Args[0] + " providers login neuraldeep` or edit config.yaml"}
	}
	lines := make([]string, 0, len(cfg.Providers))
	for i := range cfg.Providers {
		prov := &cfg.Providers[i]
		lines = append(lines, "  "+prov.Name+" ("+prov.Type+"): "+providerCredentialSummary(cfg, prov)+neuralDeepEndpointNote(prov)+opencodeEndpointNote(prov))
	}
	for i := range cfg.Providers {
		if w := providerAimWarning(&cfg.Providers[i]); w != "" {
			lines = append(lines, w)
		}
	}
	return lines
}

// providerAimWarning reports a provider that is aimed at the official OpenAI
// endpoint by omission and cannot authenticate there. The configuration is
// legal - it is what a real OpenAI user writes - so this is a warning and not
// an error, but left alone every request ends in a 401 whose text says nothing
// about which provider sent it. `config.example.yaml` ships exactly this shape,
// so the warning is what a first run reads instead of a bare 401.
func providerAimWarning(prov *config.ProviderConfig) string {
	if prov.Type != "openai" || strings.TrimSpace(prov.APIBase) != "" {
		return ""
	}
	if explicitKeySource(prov) != "" {
		return ""
	}
	return "  ! " + prov.Name + ": no api_base, so requests go to " + llm.OpenAIDefaultAPIBase() +
		", and no credential is configured; set api_base to your own endpoint, or provide a key via api_key, api_key_command or " +
		config.ProviderAPIKeyEnvVarName(prov.Name)
}

// neuralDeepEndpointNote names the deployment when a row is not on the default
// one, so `providers list` shows which mirror it talks to. Rows on the default
// endpoint read exactly as they did before.
func neuralDeepEndpointNote(prov *config.ProviderConfig) string {
	if prov.Type != "neuraldeep" {
		return ""
	}
	base, ok := llm.NormalizeNeuralDeepAPIBase(prov.APIBase)
	if !ok || base == llm.NeuralDeepDefaultAPIBase() {
		return ""
	}
	return " [" + base + "]"
}

func providerCredentialSummary(cfg *config.Config, prov *config.ProviderConfig) string {
	switch prov.Type {
	case "kimi":
		if src := explicitKeySource(prov); src != "" {
			return src
		}
		if prov.Mode == "platform" {
			return "no Platform key"
		}
		switch providerlogin.KimiSource(cfg, prov) {
		case "managed":
			return "connected via Coddy-managed Kimi credential"
		case "cli":
			return "connected via Kimi CLI login"
		default:
			return "no usable Kimi credential"
		}
	case "acp":
		if prov.ACP == nil || strings.TrimSpace(prov.ACP.Command) == "" {
			return "no agent; set acp.command"
		}
		summary := "runs the agent `" + strings.TrimSpace(strings.Join(append([]string{prov.ACP.Command}, prov.ACP.Args...), " ")) + "`, which signs in on its own"
		if m := strings.TrimSpace(prov.ACP.AuthMethod); m != "" {
			summary += " (authenticate: " + m + ")"
		}
		return summary
	case "devin":
		return devinCredentialSummary(cfg, prov)
	case "opencode":
		return opencodeCredentialSummary(cfg, prov)
	case "codex":
		cliLogin := cfg.ProviderMayUseCLILogin(prov.Name, "codex")
		st, err := llm.InspectCodexAuth(config.CodexAuthPath(cfg.Paths.Home, prov.Name), cliLogin)
		if err != nil || !st.Connected {
			if !cliLogin && llm.CodexCLILoginPresent() {
				return "not connected (the Codex CLI login serves " + llm.CLILoginServes(cfg, "codex") + "); run `" + os.Args[0] + " providers login " + prov.Name + "`"
			}
			return "not connected; run `" + os.Args[0] + " providers login " + prov.Name + "`"
		}
		// This line is the only credential report for codex rows, so it names
		// the file the token actually comes from and the account behind it.
		source := "Coddy-managed credential"
		if st.Source == "codex_cli" {
			source = "Codex CLI login " + llm.CodexCLIAuthPath()
		}
		account := st.AccountID
		if account == "" {
			account = "unknown"
		}
		return "connected via ChatGPT (" + source + "), account " + account
	case "neuraldeep":
		st, err := llm.InspectNeuralDeepAuth(config.NeuralDeepAuthPath(cfg.Paths.Home, prov.Name))
		explicit := explicitKeySource(prov)
		switch {
		case err != nil:
			return "login unreadable: " + err.Error()
		case explicit != "" && st.Connected:
			return explicit + " overrides the NeuralDeep login (" + st.Masked + "); remove it to use the login"
		case explicit != "":
			return explicit
		case st.Connected:
			return "signed in to NeuralDeep (" + st.Masked + ")"
		default:
			return "no credentials; run `" + os.Args[0] + " providers login " + prov.Name + "`"
		}
	default:
		if src := explicitKeySource(prov); src != "" {
			return src
		}
		return "no credentials; set api_key or " + config.ProviderAPIKeyEnvVarName(prov.Name)
	}
}

// explicitKeySource names the non-OAuth credential source, if any.
func explicitKeySource(prov *config.ProviderConfig) string {
	if strings.TrimSpace(prov.APIKey) != "" {
		return "api_key from config.yaml"
	}
	if strings.TrimSpace(prov.APIKeyCommand) != "" {
		return "api_key_command"
	}
	env := config.ProviderAPIKeyEnvVarName(prov.Name)
	if strings.TrimSpace(os.Getenv(env)) != "" {
		return env + " env var"
	}
	return ""
}

// openBrowserFn opens a URL in the user's default browser, best-effort. It is
// a variable so tests (and callers that must not spawn processes) can replace
// it; the printed URL always remains the source of truth.
var openBrowserFn = platform.OpenBrowser

// localBrowserAvailableFn is a variable so tests can decide what the machine
// looks like without touching the environment.
var localBrowserAvailableFn = platform.LocalBrowserAvailable
