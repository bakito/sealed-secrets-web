package handler

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"

	ssv1alpha1 "github.com/bitnami/sealed-secrets/pkg/apis/sealedsecrets/v1alpha1"
	ssclient "github.com/bitnami/sealed-secrets/pkg/client/clientset/versioned/typed/sealedsecrets/v1alpha1"
	ssfake "github.com/bitnami/sealed-secrets/pkg/client/clientset/versioned/typed/sealedsecrets/v1alpha1/fake"
	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	typedv1 "k8s.io/client-go/kubernetes/typed/core/v1"
	ktesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/bakito/sealed-secrets-web/pkg/config"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("loading secrets with the caller's token", func() {
	const (
		// may list / read everything
		admin = "admin-token"
		// may list / read in namespace ns1 only
		limited = "limited-token"
	)
	var (
		cfg       *config.Config
		appClient *fake.Clientset
		appSS     *ssfake.FakeBitnamiV1alpha1
		tokens    []string
	)

	sealed := []ssv1alpha1.SealedSecret{
		{Name: "s1", Namespace: "ns1"},
		{Name: "s2", Namespace: "ns2"},
	}

	// userClients simulates the authentication and RBAC of the API server
	userClients := func(token string) (typedv1.CoreV1Interface, ssclient.BitnamiV1alpha1Interface, error) {
		tokens = append(tokens, token)
		check := func(action ktesting.Action) (bool, runtime.Object, error) {
			res := schema.GroupResource{Resource: action.GetResource().Resource}
			switch {
			case token != admin && token != limited:
				return true, nil, apierrors.NewUnauthorized("Unauthorized")
			case token == limited && action.GetNamespace() != "ns1":
				return true, nil, apierrors.NewForbidden(res, "", errors.New("rbac"))
			}
			return false, nil, nil
		}
		client := fake.NewClientset(
			&corev1.Secret{Name: "s1", Namespace: "ns1"},
			&corev1.Secret{Name: "s2", Namespace: "ns2"},
		)
		client.PrependReactor("*", "*", check)
		ss := &ssfake.FakeBitnamiV1alpha1{Fake: &ktesting.Fake{}}
		ss.AddReactor("*", "*", check)
		setupSealedSecretsReactor(ss, sealed)
		return client.CoreV1(), ss, nil
	}

	get := func(path, authorization string) *httptest.ResponseRecorder {
		h := NewHandler(appClient.CoreV1(), appSS, userClients, cfg)
		r := gin.New()
		r.GET("/secret/:namespace/:name", RequireSecretLoad(cfg), h.Secret)
		r.GET("/secrets", RequireSecretLoad(cfg), h.AllSecrets)
		r.GET("/capabilities", Capabilities(cfg))
		req, _ := http.NewRequest(http.MethodGet, path, http.NoBody)
		req.Header.Set("Accept", "application/json")
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		req.Header.Set("X-Forwarded-Groups", "dev")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	names := func(w *httptest.ResponseRecorder) []string {
		Ω(w.Code).Should(Equal(http.StatusOK), w.Body.String())
		var res struct{ Secrets []Secret }
		Ω(json.Unmarshal(w.Body.Bytes(), &res)).Should(Succeed())
		names := []string{}
		for _, s := range res.Secrets {
			names = append(names, s.Namespace+"/"+s.Name)
		}
		return names
	}

	BeforeEach(func() {
		tokens = nil
		cfg = &config.Config{GroupsHeader: "X-Forwarded-Groups", UserTokenHeader: "Authorization"}
		appClient = fake.NewClientset(
			&corev1.Namespace{Name: "ns1"},
			&corev1.Namespace{Name: "ns2"},
		)
		appSS = &ssfake.FakeBitnamiV1alpha1{Fake: &ktesting.Fake{}}
	})

	AfterEach(func() {
		By("using the identity of the app for namespaces only")
		Ω(appSS.Actions()).Should(BeEmpty())
		for _, a := range appClient.Actions() {
			Ω(a.GetResource().Resource).Should(Equal("namespaces"))
		}
	})

	It("rejects callers without a token", func() {
		for _, authorization := range []string{"", "Bearer", "Bearer ", "Basic YTpi"} {
			Ω(get("/secrets", authorization).Code).Should(Equal(http.StatusForbidden))
			Ω(get("/secret/ns1/s1", authorization).Code).Should(Equal(http.StatusForbidden))
			Ω(get("/capabilities", authorization).Body.String()).Should(Equal(`{"loadSecrets":false}`))
		}
		Ω(tokens).Should(BeEmpty())
		Ω(appClient.Actions()).Should(BeEmpty())
	})

	It("reports loading as available with a token", func() {
		Ω(get("/capabilities", "Bearer "+limited).Body.String()).Should(Equal(`{"loadSecrets":true}`))
	})

	It("returns 401 if the API server rejects the token", func() {
		Ω(get("/secrets", "Bearer forged").Code).Should(Equal(http.StatusUnauthorized))
		Ω(get("/secret/ns1/s1", "Bearer forged").Code).Should(Equal(http.StatusUnauthorized))
		Ω(appClient.Actions()).Should(BeEmpty())
	})

	It("reads secrets according to the permissions of the caller", func() {
		Ω(get("/secret/ns2/s2", "Bearer "+admin).Code).Should(Equal(http.StatusOK))
		Ω(get("/secret/ns1/s1", "Bearer "+limited).Code).Should(Equal(http.StatusOK))
		Ω(get("/secret/ns2/s2", "Bearer "+limited).Code).Should(Equal(http.StatusForbidden))
		Ω(tokens).Should(Equal([]string{admin, limited, limited}))
	})

	It("lists all namespaces with a single call if the caller may", func() {
		Ω(names(get("/secrets", "Bearer "+admin))).Should(Equal([]string{"ns1/s1", "ns2/s2"}))
		Ω(appClient.Actions()).Should(BeEmpty())
	})

	It("lists only the namespaces the caller has access to", func() {
		Ω(names(get("/secrets", "Bearer "+limited))).Should(Equal([]string{"ns1/s1"}))
	})

	It("skips forbidden included namespaces", func() {
		cfg.IncludeNamespaces = []string{"ns1", "ns2"}
		Ω(names(get("/secrets", "Bearer "+limited))).Should(Equal([]string{"ns1/s1"}))
		Ω(appClient.Actions()).Should(BeEmpty())
	})

	It("applies the namespace filters", func() {
		cfg.ExcludeNamespaces = []string{"ns1"}
		Ω(names(get("/secrets", "Bearer "+admin))).Should(Equal([]string{"ns2/s2"}))
		Ω(names(get("/secrets", "Bearer "+limited))).Should(BeEmpty())

		cfg.UseRegex = true
		cfg.ExcludeNamespacesRegex = []*regexp.Regexp{regexp.MustCompile(".*2")}
		Ω(names(get("/secrets", "Bearer "+limited))).Should(Equal([]string{"ns1/s1"}))
	})

	It("applies the allowed groups in addition", func() {
		cfg.LoadSecretsAllowedGroups = map[string][]string{"dev": {"ns2"}}
		Ω(names(get("/secrets", "Bearer "+admin))).Should(Equal([]string{"ns2/s2"}))
		Ω(get("/secret/ns1/s1", "Bearer "+admin).Code).Should(Equal(http.StatusForbidden))
		Ω(names(get("/secrets", "Bearer "+limited))).Should(BeEmpty())
		Ω(get("/secret/ns2/s2", "Bearer "+limited).Code).Should(Equal(http.StatusForbidden))
	})

	It("does not report missing permissions of the app as denied access of the caller", func() {
		appClient.PrependReactor("list", "namespaces", func(ktesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "namespaces"}, "", errors.New("rbac"))
		})
		Ω(get("/secrets", "Bearer "+limited).Code).Should(Equal(http.StatusInternalServerError))
	})

	It("never falls back to the identity of the app", func() {
		h := NewHandler(appClient.CoreV1(), appSS, nil, cfg)
		_, err := h.forCaller(http.Header{"Authorization": {"Bearer " + admin}})
		Ω(err).Should(HaveOccurred())
	})
})

var _ = Describe("BuildUserClients", func() {
	var (
		server *httptest.Server
		mu     sync.Mutex
		seen   []string
		certs  int
		conf   clientcmd.ClientConfig
	)

	BeforeEach(func() {
		seen, certs = nil, 0
		server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			seen = append(seen, r.Header.Get("Authorization"))
			certs += len(r.TLS.PeerCertificates)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`))
		}))
		server.TLS = &tls.Config{ClientAuth: tls.RequestClientCert, MinVersion: tls.VersionTLS12}
		server.StartTLS()
		DeferCleanup(server.Close)

		// the app itself has a token and a client certificate
		conf = clientcmd.NewDefaultClientConfig(clientcmdapi.Config{
			Clusters: map[string]*clientcmdapi.Cluster{"c": {Server: server.URL, InsecureSkipTLSVerify: true}},
			AuthInfos: map[string]*clientcmdapi.AuthInfo{"app": {
				Token:             "app-token",
				ClientCertificate: "../../testdata/cert.pem",
				ClientKey:         "../../testdata/key.pem",
			}},
			Contexts:       map[string]*clientcmdapi.Context{"x": {Cluster: "c", AuthInfo: "app"}},
			CurrentContext: "x",
		}, &clientcmd.ConfigOverrides{})
	})

	It("is off unless a token header is configured and loading is enabled", func() {
		for _, cfg := range []*config.Config{{}, {UserTokenHeader: "Authorization", DisableLoadSecrets: true}} {
			clients, err := BuildUserClients(conf, cfg)
			Ω(err).ShouldNot(HaveOccurred())
			Ω(clients).Should(BeNil())
		}
	})

	It("sends only the token of the caller", func(ctx SpecContext) {
		By("checking that the app's own client sends its credentials")
		appCore, _, err := BuildClients(conf, false)
		Ω(err).ShouldNot(HaveOccurred())
		_, err = (&SecretsHandler{coreClient: appCore, config: &config.Config{}}).GetSecret(ctx, "ns", "name")
		Ω(apierrors.IsNotFound(err)).Should(BeTrue())
		Ω(seen).Should(Equal([]string{"Bearer app-token"}))
		Ω(certs).Should(BeNumerically(">", 0))
		seen, certs = nil, 0

		clients, err := BuildUserClients(conf, &config.Config{UserTokenHeader: "Authorization"})
		Ω(err).ShouldNot(HaveOccurred())
		for _, token := range []string{"alice", "bob"} {
			coreClient, ssCl, err := clients(token)
			Ω(err).ShouldNot(HaveOccurred())
			h := &SecretsHandler{coreClient: coreClient, ssclient: ssCl, config: &config.Config{}}
			_, err = h.GetSecret(ctx, "ns", "name")
			Ω(apierrors.IsNotFound(err)).Should(BeTrue())
			_, err = h.listForNamespace(ctx, "ns")
			Ω(apierrors.IsNotFound(err)).Should(BeTrue())
		}
		Ω(seen).Should(Equal([]string{"Bearer alice", "Bearer alice", "Bearer bob", "Bearer bob"}))
		Ω(certs).Should(BeZero())
	})

	It("rejects an empty token", func() {
		clients, err := BuildUserClients(conf, &config.Config{UserTokenHeader: "Authorization"})
		Ω(err).ShouldNot(HaveOccurred())
		_, _, err = clients("")
		Ω(err).Should(HaveOccurred())
	})
})
