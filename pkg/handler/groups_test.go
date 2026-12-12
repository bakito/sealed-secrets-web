package handler

import (
	"net/http"
	"net/http/httptest"

	"github.com/gin-gonic/gin"

	"github.com/bakito/sealed-secrets-web/pkg/config"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("secret loading access", func() {
	var cfg *config.Config

	serve := func(groups string) *httptest.ResponseRecorder {
		r := gin.New()
		r.GET("/guarded", RequireSecretLoad(cfg), func(c *gin.Context) { c.String(http.StatusOK, "s3cr3t-data") })
		r.GET("/capabilities", Capabilities(cfg))
		req, _ := http.NewRequest(http.MethodGet, "/guarded", http.NoBody)
		if groups != "" {
			req.Header.Set("X-Forwarded-Groups", groups)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	capabilities := func(groups string) string {
		r := gin.New()
		r.GET("/capabilities", Capabilities(cfg))
		req, _ := http.NewRequest(http.MethodGet, "/capabilities", http.NoBody)
		if groups != "" {
			req.Header.Set("X-Forwarded-Groups", groups)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		Ω(w.Code).Should(Equal(http.StatusOK))
		return w.Body.String()
	}

	BeforeEach(func() {
		cfg = &config.Config{GroupsHeader: "X-Forwarded-Groups"}
	})

	It("passes everyone when no groups are configured", func() {
		Ω(serve("").Code).Should(Equal(http.StatusOK))
		Ω(capabilities("")).Should(Equal(`{"loadSecrets":true}`))
	})

	It("allows a caller in an allowed group", func() {
		cfg.LoadSecretsAllowedGroups = map[string][]string{"admins": nil}
		Ω(serve("dev,admins").Code).Should(Equal(http.StatusOK))
		Ω(capabilities("dev,admins")).Should(Equal(`{"loadSecrets":true}`))
	})

	It("rejects a caller outside the groups without data", func() {
		cfg.LoadSecretsAllowedGroups = map[string][]string{"admins": nil}
		for _, groups := range []string{"dev", ""} {
			w := serve(groups)
			Ω(w.Code).Should(Equal(http.StatusForbidden))
			Ω(w.Body.String()).ShouldNot(ContainSubstring("s3cr3t-data"))
			Ω(capabilities(groups)).Should(Equal(`{"loadSecrets":false}`))
		}
	})

	It("limits a caller to the namespaces of their group", func() {
		cfg.LoadSecretsAllowedGroups = map[string][]string{"dev": {"ns-a"}}
		get := func(path string) int {
			r := gin.New()
			r.GET("/secret/:namespace/:name", RequireSecretLoad(cfg), func(c *gin.Context) { c.Status(http.StatusOK) })
			req, _ := http.NewRequest(http.MethodGet, path, http.NoBody)
			req.Header.Set("X-Forwarded-Groups", "dev")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			return w.Code
		}
		Ω(get("/secret/ns-a/x")).Should(Equal(http.StatusOK))
		Ω(get("/secret/ns-b/x")).Should(Equal(http.StatusForbidden))
		Ω(capabilities("dev")).Should(Equal(`{"loadSecrets":true}`))
	})

	It("rejects everyone when loading is disabled", func() {
		cfg.DisableLoadSecrets = true
		cfg.LoadSecretsAllowedGroups = map[string][]string{"admins": nil}
		Ω(serve("admins").Code).Should(Equal(http.StatusForbidden))
		Ω(capabilities("admins")).Should(Equal(`{"loadSecrets":false}`))
	})
})
