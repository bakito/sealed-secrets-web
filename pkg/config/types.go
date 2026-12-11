package config

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

func Parse() (*Config, error) {
	return parseInternal(newFlags())
}

func parseInternal(f *flags) (*Config, error) {
	flag.Parse()
	cfg := &Config{
		Web: Web{
			Port:    *f.port,
			Context: *f.webContext,
			Logger:  *f.enableWebLogs,
		},
		PrintVersion:          *f.printVersion,
		DisableLoadSecrets:    *f.disableLoadSecrets,
		ShowOnlySyncedSecrets: *f.showOnlySyncedSecrets,
		UseRegex:              *f.useRegex,
		GroupsHeader:          *f.groupsHeader,
		GroupsTokenHeader:     *f.groupsTokenHeader,
		GroupsClaim:           *f.groupsClaim,
	}

	if *f.loadSecretsAllowedGroups != "" {
		cfg.LoadSecretsAllowedGroups = SplitGroups(*f.loadSecretsAllowedGroups)
	}

	if *f.kubesealArgs != "" {
		log.Println(
			"Argument 'kubeseal-arguments' is deprecated use (sealed-secrets-service-name, sealed-secrets-service-namespace or sealed-secrets-cert-url).",
		)
	}
	if *f.webExternalURL != "" {
		log.Println("Argument 'web-external-url' is deprecated use (web-context).")
	}

	if *f.sealedSecretsCertURL != "" {
		cfg.SealedSecrets.CertURL = *f.sealedSecretsCertURL
	}
	if *f.sealedSecretsServiceName != "" {
		cfg.SealedSecrets.Service = *f.sealedSecretsServiceName
	}
	if *f.sealedSecretsServiceNamespace != "" {
		cfg.SealedSecrets.Namespace = *f.sealedSecretsServiceNamespace
	}
	if *f.excludeNamespaces != "" {
		cfg.ExcludeNamespaces = strings.Split(*f.excludeNamespaces, " ")
	}
	if *f.includeNamespaces != "" {
		cfg.IncludeNamespaces = strings.Split(*f.includeNamespaces, " ")
	}

	if *f.initialSecretFile != "" {
		b, err := os.ReadFile(*f.initialSecretFile)
		if err != nil {
			return nil, err
		}
		cfg.InitialSecret = string(b)
	}

	if *f.config != "" {
		b, err := os.ReadFile(*f.config)
		if err != nil {
			return nil, err
		}

		if err := yaml.Unmarshal(b, cfg); err != nil {
			return nil, err
		}
	}

	if cfg.FieldFilter == nil {
		cfg.FieldFilter = &FieldFilter{
			Skip: [][]string{},
			SkipIfNil: [][]string{
				{"metadata", "creationTimestamp"},
				{"spec", "template", "data"},
				{"spec", "template", "metadata", "creationTimestamp"},
			},
		}
	}

	cfg.Web.Context = sanitizeWebContext(cfg)

	cfg.Ctx = context.Background()

	if cfg.UseRegex {
		for _, ns := range cfg.IncludeNamespaces {
			r, err := regexp.Compile(ns)
			if err != nil {
				log.Printf("Skipping include Statement as its no valid Regexp: %s", r)
				continue
			}
			cfg.IncludeNamespacesRegex = append(cfg.IncludeNamespacesRegex, r)
		}
		for _, ns := range cfg.ExcludeNamespaces {
			r, err := regexp.Compile(ns)
			if err != nil {
				log.Printf("Skipping exclude Statement as its no valid Regexp: %s", r)
				continue
			}
			cfg.ExcludeNamespacesRegex = append(cfg.ExcludeNamespacesRegex, r)
		}
	}

	log.Printf("Loaded includeNamespaces: %s\n", strings.Join(cfg.IncludeNamespaces, ", "))
	log.Printf("Loaded excludeNamespaces: %s\n", strings.Join(cfg.ExcludeNamespaces, ", "))
	log.Printf("RegEx enabled: %t\n", cfg.UseRegex)

	return cfg, nil
}

func sanitizeWebContext(cfg *Config) string {
	wc := cfg.Web.Context
	if !strings.HasPrefix(wc, "/") &&
		!strings.HasPrefix(wc, "http://") &&
		!strings.HasPrefix(wc, "https://") {
		wc = "/" + wc
	}
	if !strings.HasSuffix(wc, "/") {
		wc += "/"
	}
	return wc
}

type Config struct {
	Web                   Web          `yaml:"web"`
	FieldFilter           *FieldFilter `yaml:"fieldFilter,omitempty"`
	PrintVersion          bool         `yaml:"printVersion"`
	DisableLoadSecrets    bool         `yaml:"disableLoadSecrets"`
	ShowOnlySyncedSecrets bool         `yaml:"showOnlySyncedSecrets"`
	// LoadSecretsAllowedGroups restricts loading of existing secrets to callers in these groups (unset: everyone).
	LoadSecretsAllowedGroups []string `yaml:"loadSecretsAllowedGroups"`
	// GroupsHeader names the header set by a trusted auth proxy carrying the caller's comma separated groups.
	GroupsHeader string `yaml:"groupsHeader"`
	// GroupsTokenHeader, if set, names the header carrying a JWT (e.g. Authorization or X-Forwarded-Access-Token)
	// forwarded by a trusted auth proxy; groups are then read from its GroupsClaim instead of GroupsHeader.
	GroupsTokenHeader      string           `yaml:"groupsTokenHeader"`
	GroupsClaim            string           `yaml:"groupsClaim"`
	IncludeNamespaces      []string         `yaml:"includeNamespaces"`
	ExcludeNamespaces      []string         `yaml:"excludeNamespaces"`
	IncludeNamespacesRegex []*regexp.Regexp `yaml:"-"`
	ExcludeNamespacesRegex []*regexp.Regexp `yaml:"-"`
	UseRegex               bool             `yaml:"useRegex"`
	SealedSecrets          SealedSecrets    `yaml:"sealedSecrets"`
	InitialSecret          string           `yaml:"initialSecret"`
	Ctx                    context.Context  `yaml:"-"` //nolint:containedctx
}

// SplitGroups splits a comma separated group list, trimming spaces and dropping empty entries.
func SplitGroups(s string) []string {
	var groups []string
	for g := range strings.SplitSeq(s, ",") {
		if g = strings.TrimSpace(g); g != "" {
			groups = append(groups, g)
		}
	}
	return groups
}

// MayLoadSecrets reports whether the caller (identified by the groups header or token) may load existing secrets.
// An empty allowed-groups list means everyone, unless loading is disabled globally.
func (c *Config) MayLoadSecrets(h http.Header) bool {
	if c.DisableLoadSecrets {
		return false
	}
	if len(c.LoadSecretsAllowedGroups) == 0 {
		return true
	}
	return slices.ContainsFunc(c.callerGroups(h), func(g string) bool {
		return slices.Contains(c.LoadSecretsAllowedGroups, g)
	})
}

type Web struct {
	Port    int    `yaml:"port"`
	Context string `yaml:"context"`
	Logger  bool   `yaml:"logger"`
}

type SealedSecrets struct {
	Service             string        `yaml:"service"`
	Namespace           string        `yaml:"namespace"`
	CertURL             string        `yaml:"certURL,omitempty"`
	CertRefreshInterval time.Duration `yaml:"certRefreshInterval,omitempty"`
}

func (ss SealedSecrets) String() string {
	if ss.CertURL != "" {
		return "Cert URL: " + ss.CertURL
	}
	return fmt.Sprintf("Namespace: %s / ServiceName: %s", ss.Namespace, ss.Service)
}

type flags struct {
	disableLoadSecrets            *bool
	showOnlySyncedSecrets         *bool
	loadSecretsAllowedGroups      *string
	groupsHeader                  *string
	groupsTokenHeader             *string
	groupsClaim                   *string
	enableWebLogs                 *bool
	includeNamespaces             *string
	excludeNamespaces             *string
	useRegex                      *bool
	kubesealArgs                  *string
	sealedSecretsServiceName      *string
	port                          *int
	config                        *string
	printVersion                  *bool
	webContext                    *string
	webExternalURL                *string
	initialSecretFile             *string
	sealedSecretsCertURL          *string
	sealedSecretsServiceNamespace *string
}

func newFlags() *flags {
	return &flags{
		disableLoadSecrets: flag.Bool(
			"disable-load-secrets",
			false,
			"Disable the loading of existing secrets",
		),
		showOnlySyncedSecrets: flag.Bool(
			"show-only-synced-secrets",
			false,
			"Show only successfully synced SealedSecrets in the list (filters out failed/unsynced secrets)",
		),
		loadSecretsAllowedGroups: flag.String(
			"load-secrets-allowed-groups",
			"",
			"Optional comma separated list of groups allowed to load existing secrets (groups are read from groups-header)",
		),
		groupsHeader: flag.String(
			"groups-header",
			"X-Forwarded-Groups",
			"Header set by a trusted auth proxy containing the caller's comma separated groups",
		),
		groupsTokenHeader: flag.String(
			"groups-token-header",
			"",
			"Header with a JWT forwarded by a trusted auth proxy (e.g. Authorization); if set, groups are read from the token claim instead of groups-header. The token signature is not verified",
		),
		groupsClaim: flag.String(
			"groups-claim",
			"groups",
			"Name of the token claim containing the groups (array or comma separated string)",
		),
		enableWebLogs: flag.Bool("enable-web-logs", false, "Enable web logs"),
		includeNamespaces: flag.String(
			"include-namespaces",
			"",
			"Optional space separated list if namespaces to be included in the sealed secret search",
		),
		excludeNamespaces: flag.String(
			"exclude-namespaces",
			"",
			"Optional space separated list if namespaces to be excluded in the sealed secret search",
		),
		useRegex: flag.Bool(
			"use-regex",
			false,
			"Use Regex for include/exclude Namespaces",
		),
		kubesealArgs: flag.String(
			"kubeseal-arguments",
			"",
			"Deprecated use (sealed-secrets-service-name, sealed-secrets-service-namespace or sealed-secrets-cert-url)",
		),
		sealedSecretsServiceName: flag.String(
			"sealed-secrets-service-name",
			"sealed-secrets",
			"Name of the sealed secrets service",
		),
		sealedSecretsServiceNamespace: flag.String(
			"sealed-secrets-service-namespace",
			"sealed-secrets",
			"Namespace of the sealed secrets service",
		),
		sealedSecretsCertURL: flag.String(
			"sealed-secrets-cert-url",
			"",
			"URL sealed secrets certificate (required if sealed secrets is not reachable with in cluster service)",
		),
		initialSecretFile: flag.String(
			"initial-secret-file",
			"",
			"Define a file with the initial secret to be displayed. If empty, defaults are used.",
		),
		webExternalURL: flag.String("web-external-url", "", "Deprecated use (web-context)"),
		webContext: flag.String(
			"web-context",
			"/",
			"The context the application is running on. (for example, if it is served via a reverse proxy)",
		),
		printVersion: flag.Bool("version", false, "Print version information and exit"),
		port: flag.Int(
			"port",
			8080,
			"Define the port to run the application on. (default: 8080)",
		),
		config: flag.String("config", "", "Define the config file"),
	}
}
