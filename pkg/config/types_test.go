package config

import (
	"encoding/base64"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var testGroupsConfigFile = "../../testdata/config-groups.yaml"

var _ = Describe("Types", func() {
	Context("sanitizeWebContext", func() {
		var cfg *Config
		BeforeEach(func() {
			cfg = &Config{Web: Web{}}
		})
		DescribeTable("web context is formatted correctly",
			func(context string, expected string) {
				cfg.Web.Context = context
				Ω(sanitizeWebContext(cfg)).Should(Equal(expected))
			},
			Entry("trailing / is added", "/ssw", "/ssw/"),
			Entry("leading / is added", "ssw/", "/ssw/"),
			Entry("leading  and trailing / are added", "ssw", "/ssw/"),
			Entry("correct path is not changed", "/ssw/", "/ssw/"),

			Entry("trailing / is added with http", "http://ssw", "http://ssw/"),
			Entry("http with trailing / should not be changed", "http://ssw/", "http://ssw/"),

			Entry("trailing / is added with https", "https://ssw", "https://ssw/"),
			Entry("https with trailing / should not be changed", "https://ssw/", "https://ssw/"),
		)
	})
	Context("SealedSecrets", func() {
		var ss *SealedSecrets
		BeforeEach(func() {
			ss = &SealedSecrets{}
		})
		Context("String", func() {
			It("should print the cert URL", func() {
				ss.CertURL = "https://cert.url"
				Ω(ss.String()).Should(Equal("Cert URL: https://cert.url"))
			})
			It("should print the service name and namespace", func() {
				ss.Namespace = "sealed-secrets"
				ss.Service = "sealed-secrets-svc"
				Ω(ss.String()).Should(Equal("Namespace: sealed-secrets / ServiceName: sealed-secrets-svc"))
			})
		})
	})
	Context("Parse", func() {
		var (
			cfg *Config
			err error
			f   *flags
		)
		BeforeEach(func() {
			resetFlagsForTesting()
			f = newFlags()
			f.config = &testConfigFile
		})
		It("should set the sealedSecretsCertURL", func() {
			f.sealedSecretsCertURL = new("cert.url")
			cfg, err = parseInternal(f)
			Ω(cfg.SealedSecrets.CertURL).Should(Equal("cert.url"))
			Ω(cfg.SealedSecrets.Namespace).Should(Equal("sealed-secrets"))
			Ω(cfg.SealedSecrets.Service).Should(Equal("sealed-secrets"))
		})
		It("should set the service namespace and name", func() {
			f.sealedSecretsServiceName = new("name")
			f.sealedSecretsServiceNamespace = new("namespace")
			cfg, err = parseInternal(f)
			Ω(err).ShouldNot(HaveOccurred())
			Ω(cfg.SealedSecrets.CertURL).Should(BeEmpty())
			Ω(cfg.SealedSecrets.Namespace).Should(Equal("namespace"))
			Ω(cfg.SealedSecrets.Service).Should(Equal("name"))
		})
		It("should set included namespaces correctly", func() {
			f.includeNamespaces = new("foo bar")
			cfg, err = parseInternal(f)
			Ω(err).ShouldNot(HaveOccurred())
			Ω(cfg.IncludeNamespaces).Should(ContainElements("foo", "bar"))
		})
		It("should default the groups header and have no allowed groups", func() {
			cfg, err = parseInternal(f)
			Ω(err).ShouldNot(HaveOccurred())
			Ω(cfg.GroupsHeader).Should(Equal("X-Forwarded-Groups"))
			Ω(cfg.LoadSecretsAllowedGroups).Should(BeEmpty())
		})
		It("should set allowed groups and header from flags", func() {
			f.loadSecretsAllowedGroups = new(" admins, ,dev = ns-a:ns-b: ")
			f.groupsHeader = new("X-Auth-Groups")
			cfg, err = parseInternal(f)
			Ω(err).ShouldNot(HaveOccurred())
			Ω(cfg.LoadSecretsAllowedGroups).Should(Equal(map[string][]string{"admins": nil, "dev": {"ns-a", "ns-b"}}))
			Ω(cfg.GroupsHeader).Should(Equal("X-Auth-Groups"))
		})
		It("should read allowed groups and header from the config file", func() {
			f.config = &testGroupsConfigFile
			cfg, err = parseInternal(f)
			Ω(err).ShouldNot(HaveOccurred())
			Ω(cfg.LoadSecretsAllowedGroups).Should(HaveLen(2))
			Ω(cfg.LoadSecretsAllowedGroups["admins"]).Should(BeEmpty())
			Ω(cfg.LoadSecretsAllowedGroups["dev"]).Should(Equal([]string{"team-a"}))
			Ω(cfg.GroupsHeader).Should(Equal("X-Auth-Groups"))
			Ω(cfg.GroupsTokenHeader).Should(Equal("Authorization"))
			Ω(cfg.GroupsClaim).Should(Equal("roles"))
			Ω(cfg.UserTokenHeader).Should(Equal("X-Forwarded-Access-Token"))
		})
		It("should default the token header to off and the claim to groups", func() {
			cfg, err = parseInternal(f)
			Ω(err).ShouldNot(HaveOccurred())
			Ω(cfg.GroupsTokenHeader).Should(BeEmpty())
			Ω(cfg.GroupsClaim).Should(Equal("groups"))
		})
		It("should set the token header and claim from flags", func() {
			f.groupsTokenHeader = new("X-Forwarded-Access-Token")
			f.groupsClaim = new("roles")
			cfg, err = parseInternal(f)
			Ω(err).ShouldNot(HaveOccurred())
			Ω(cfg.GroupsTokenHeader).Should(Equal("X-Forwarded-Access-Token"))
			Ω(cfg.GroupsClaim).Should(Equal("roles"))
		})
		It("should default the user token header to off", func() {
			cfg, err = parseInternal(f)
			Ω(err).ShouldNot(HaveOccurred())
			Ω(cfg.UserTokenHeader).Should(BeEmpty())
		})
		It("should set the user token header from flags", func() {
			f.userTokenHeader = new("Authorization")
			cfg, err = parseInternal(f)
			Ω(err).ShouldNot(HaveOccurred())
			Ω(cfg.UserTokenHeader).Should(Equal("Authorization"))
		})
		It("should read the initial secrets file", func() {
			f.initialSecretFile = &testConfigFile
			cfg, err = parseInternal(f)
			Ω(err).ShouldNot(HaveOccurred())
			Ω(cfg.InitialSecret).ShouldNot(BeEmpty())
		})
	})
})

var _ = Describe("MayLoadSecrets", func() {
	DescribeTable(
		"authorizes by group",
		func(cfg Config, header string, expected bool) {
			h := http.Header{}
			if header != "" {
				h.Set("X-Forwarded-Groups", header)
			}
			Ω(cfg.MayLoadSecrets(h)).Should(Equal(expected))
		},
		Entry("unset: everyone", Config{GroupsHeader: "X-Forwarded-Groups"}, "", true),
		Entry(
			"allowed group",
			Config{GroupsHeader: "X-Forwarded-Groups", LoadSecretsAllowedGroups: map[string][]string{"admins": nil}},
			"dev,admins",
			true,
		),
		Entry(
			"trim and empty entries",
			Config{GroupsHeader: "X-Forwarded-Groups", LoadSecretsAllowedGroups: map[string][]string{"admins": nil}},
			" , admins ",
			true,
		),
		Entry(
			"other group",
			Config{GroupsHeader: "X-Forwarded-Groups", LoadSecretsAllowedGroups: map[string][]string{"admins": nil}},
			"dev",
			false,
		),
		Entry(
			"no header",
			Config{GroupsHeader: "X-Forwarded-Groups", LoadSecretsAllowedGroups: map[string][]string{"admins": nil}},
			"",
			false,
		),
		Entry(
			"exact match only",
			Config{GroupsHeader: "X-Forwarded-Groups", LoadSecretsAllowedGroups: map[string][]string{"admins": nil}},
			"admins-readonly,Admins",
			false,
		),
		Entry(
			"disable wins",
			Config{
				DisableLoadSecrets:       true,
				GroupsHeader:             "X-Forwarded-Groups",
				LoadSecretsAllowedGroups: map[string][]string{"admins": nil},
			},
			"admins",
			false,
		),
		Entry("disabled without groups", Config{DisableLoadSecrets: true}, "", false),
	)
})

var _ = Describe("LoadAccess", func() {
	cfg := Config{
		GroupsHeader: "X-Forwarded-Groups",
		LoadSecretsAllowedGroups: map[string][]string{
			"admins": nil,
			"dev":    {"ns-a", "ns-b"},
			"qa":     {"ns-b", "ns-c"},
		},
	}
	access := func(groups string) LoadAccess {
		h := http.Header{}
		h.Set("X-Forwarded-Groups", groups)
		return cfg.LoadAccess(h)
	}

	It("gives a group with no namespaces access to all of them", func() {
		a := access("admins")
		Ω(a.All).Should(BeTrue())
		Ω(a.Allows("anything")).Should(BeTrue())
	})
	It("limits a group to its namespaces", func() {
		a := access("dev")
		Ω(a.Any()).Should(BeTrue())
		Ω(a.Allows("ns-a")).Should(BeTrue())
		Ω(a.Allows("ns-c")).Should(BeFalse())
		Ω(a.Allows("")).Should(BeFalse())
	})
	It("adds up the namespaces of several groups", func() {
		a := access("dev,qa")
		Ω(a.Allows("ns-a")).Should(BeTrue())
		Ω(a.Allows("ns-c")).Should(BeTrue())
		Ω(a.Allows("ns-d")).Should(BeFalse())
	})
	It("lets one unrestricted group win over a restricted one", func() {
		Ω(access("dev,admins").All).Should(BeTrue())
	})
	It("gives unknown groups nothing", func() {
		Ω(access("ops").Any()).Should(BeFalse())
	})
	It("parses group namespace lists", func() {
		Ω(ParseGroupNamespaces("a, b=x:y ,=z,c=")).Should(Equal(map[string][]string{"a": nil, "b": {"x", "y"}, "c": nil}))
	})
})

var _ = Describe("MayLoadSecrets with a token", func() {
	jwt := func(payload string) string {
		enc := base64.RawURLEncoding.EncodeToString
		return enc([]byte(`{"alg":"none"}`)) + "." + enc([]byte(payload)) + ".sig"
	}
	cfg := func() Config {
		return Config{
			GroupsHeader:             "X-Forwarded-Groups",
			GroupsTokenHeader:        "Authorization",
			GroupsClaim:              "groups",
			LoadSecretsAllowedGroups: map[string][]string{"admins": nil},
		}
	}

	DescribeTable("reads the groups claim from the forwarded token",
		func(mod func(*Config), token string, expected bool) {
			c := cfg()
			mod(&c)
			h := http.Header{}
			if token != "" {
				h.Set(c.GroupsTokenHeader, token)
			}
			Ω(c.MayLoadSecrets(h)).Should(Equal(expected))
		},
		Entry("array claim", func(*Config) {}, "Bearer "+jwt(`{"groups":["dev","admins"]}`), true),
		Entry("bearer prefix is case-insensitive", func(*Config) {}, "bearer "+jwt(`{"groups":["admins"]}`), true),
		Entry("raw token without prefix", func(*Config) {}, jwt(`{"groups":["admins"]}`), true),
		Entry("comma separated string claim", func(*Config) {}, "Bearer "+jwt(`{"groups":"dev, admins"}`), true),
		Entry("custom claim name", func(c *Config) { c.GroupsClaim = "roles" }, "Bearer "+jwt(`{"roles":["admins"]}`), true),
		Entry("custom token header", func(c *Config) { c.GroupsTokenHeader = "X-Forwarded-Access-Token" },
			jwt(`{"groups":["admins"]}`), true),
		Entry("other group", func(*Config) {}, "Bearer "+jwt(`{"groups":["dev"]}`), false),
		Entry("claim missing", func(*Config) {}, "Bearer "+jwt(`{"sub":"x"}`), false),
		Entry("claim of wrong type", func(*Config) {}, "Bearer "+jwt(`{"groups":42}`), false),
		Entry("non-string array entries are ignored", func(*Config) {}, "Bearer "+jwt(`{"groups":[1,"admins"]}`), true),
		Entry("no token", func(*Config) {}, "", false),
		Entry("not a jwt", func(*Config) {}, "Bearer abc", false),
		Entry("payload not base64", func(*Config) {}, "a.!!!.c", false),
		Entry("payload not json", func(*Config) {}, "a."+base64.RawURLEncoding.EncodeToString([]byte("nope"))+".c", false),
	)

	It("ignores the groups header when a token header is configured", func() {
		c := cfg()
		h := http.Header{}
		h.Set("X-Forwarded-Groups", "admins")
		Ω(c.MayLoadSecrets(h)).Should(BeFalse())
	})
})

var _ = Describe("UserToken", func() {
	DescribeTable("reads the caller's token",
		func(header, value, expected string) {
			cfg := Config{UserTokenHeader: header}
			h := http.Header{}
			h.Set("Authorization", value)
			Ω(cfg.UserToken(h)).Should(Equal(expected))
			Ω(cfg.MayLoadSecrets(h)).Should(Equal(header == "" || expected != ""))
		},
		Entry("off", "", "Bearer abc", ""),
		Entry("bearer", "Authorization", "Bearer abc", "abc"),
		Entry("bearer prefix is case-insensitive", "Authorization", "bearer  abc ", "abc"),
		Entry("raw token", "Authorization", "abc", "abc"),
		Entry("missing", "Authorization", "", ""),
		Entry("other header", "X-Forwarded-Access-Token", "Bearer abc", ""),
		Entry("bearer without token", "Authorization", "Bearer ", ""),
		Entry("other scheme", "Authorization", "Basic YTpi", ""),
	)

	It("does not override disableLoadSecrets", func() {
		cfg := Config{UserTokenHeader: "Authorization", DisableLoadSecrets: true}
		Ω(cfg.MayLoadSecrets(http.Header{"Authorization": {"Bearer abc"}})).Should(BeFalse())
	})
})
