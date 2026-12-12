package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/bitnami/sealed-secrets/pkg/apis/sealedsecrets/v1alpha1"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/bakito/sealed-secrets-web/pkg/config"
	"github.com/bakito/sealed-secrets-web/pkg/matcher"
	"github.com/bakito/sealed-secrets-web/pkg/mocks/core"
	"github.com/bakito/sealed-secrets-web/pkg/mocks/ssclient"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Main", func() {
	Context("the router is initialized successfully", func() {
		var (
			name         string
			namespace    string
			w            *httptest.ResponseRecorder
			router       *gin.Engine
			mock         *gomock.Controller
			alpha1Client *ssclient.MockBitnamiV1alpha1Interface
			ssClient     *ssclient.MockSealedSecretInterface
			coreClient   *core.MockCoreV1Interface
			secrets      *core.MockSecretInterface
			cfg          *config.Config
		)

		BeforeEach(func() {
			cfg = &config.Config{
				FieldFilter: &config.FieldFilter{},
			}
			name = uuid.NewString()
			namespace = uuid.NewString()
			w = httptest.NewRecorder()
			mock = gomock.NewController(GinkgoT())
			alpha1Client = ssclient.NewMockBitnamiV1alpha1Interface(mock)
			ssClient = ssclient.NewMockSealedSecretInterface(mock)
			coreClient = core.NewMockCoreV1Interface(mock)
			secrets = core.NewMockSecretInterface(mock)
			router = setupRouter(coreClient, alpha1Client, cfg, nil)
		})
		It("return OK on health", func() {
			req, _ := http.NewRequest(http.MethodGet, "/_health", http.NoBody)
			router.ServeHTTP(w, req)
			Ω(w.Code).Should(Equal(http.StatusOK))
			Ω(w.Body.String()).Should(Equal("OK"))
		})
		It("return version info on version", func() {
			req, _ := http.NewRequest(http.MethodGet, "/api/version", http.NoBody)
			router.ServeHTTP(w, req)
			Ω(w.Code).Should(Equal(http.StatusOK))
			Ω(w.Body.String()).Should(Equal(`{"build":"","version":"dev"}`))
		})

		It("return the index page", func() {
			req, _ := http.NewRequest(http.MethodGet, "/", http.NoBody)
			router.ServeHTTP(w, req)
			Ω(w.Code).Should(Equal(http.StatusOK))
		})

		It("redirect on any other url", func() {
			req, _ := http.NewRequest(http.MethodGet, "/foo/bar", http.NoBody)
			router.ServeHTTP(w, req)
			Ω(w.Code).Should(Equal(301))
			Ω(w.Body.String()).Should(ContainSubstring("Moved Permanently"))
		})

		It("list sealed secrets for all namespaces", func() {
			cfg.IncludeNamespaces = nil
			alpha1Client.EXPECT().SealedSecrets("").Return(ssClient)
			ssClient.EXPECT().List(gomock.Any(), gomock.Any()).Return(&v1alpha1.SealedSecretList{
				Items: []v1alpha1.SealedSecret{
					{
						Namespace: namespace, Name: name,
						Spec: v1alpha1.SealedSecretSpec{Template: v1alpha1.SecretTemplateSpec{}},
					},
				},
			}, nil)
			req, _ := http.NewRequest(http.MethodGet, "/api/secrets", http.NoBody)
			router.ServeHTTP(w, req)
			Ω(w.Code).Should(Equal(http.StatusOK))
			Ω(
				w.Body.String(),
			).Should(Equal(fmt.Sprintf(`{"secrets":[{"namespace":%q,"name":%q}]}`, namespace, name)))
		})

		It("list sealed secrets only for given namespaces", func() {
			cfg.IncludeNamespaces = []string{"a", "b"}
			router = setupRouter(coreClient, alpha1Client, cfg, nil)
			alpha1Client.EXPECT().SealedSecrets("a").Return(ssClient)
			ssClient.EXPECT().List(gomock.Any(), gomock.Any()).Return(&v1alpha1.SealedSecretList{
				Items: []v1alpha1.SealedSecret{
					{
						Namespace: "a", Name: name,
						Spec: v1alpha1.SealedSecretSpec{Template: v1alpha1.SecretTemplateSpec{}},
					},
				},
			}, nil)
			alpha1Client.EXPECT().SealedSecrets("b").Return(ssClient)
			ssClient.EXPECT().List(gomock.Any(), gomock.Any()).Return(&v1alpha1.SealedSecretList{
				Items: []v1alpha1.SealedSecret{
					{
						Namespace: "b", Name: name,
						Spec: v1alpha1.SealedSecretSpec{Template: v1alpha1.SecretTemplateSpec{}},
					},
				},
			}, nil)
			req, _ := http.NewRequest(http.MethodGet, "/api/secrets", http.NoBody)
			router.ServeHTTP(w, req)
			Ω(w.Code).Should(Equal(http.StatusOK))
			Ω(
				w.Body.String(),
			).Should(Equal(fmt.Sprintf(`{"secrets":[{"namespace":%q,"name":%q},{"namespace":%q,"name":%q}]}`, "a", name, "b", name)))
		})

		It("get secret from namespace by name", func() {
			coreClient.EXPECT().Secrets(namespace).Return(secrets)
			secrets.EXPECT().Get(gomock.Any(), name, gomock.Any()).Return(&corev1.Secret{
				Namespace: namespace, Name: name,
			}, nil)
			req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("/api/secret/%s/%s", namespace, name), http.NoBody)
			router.ServeHTTP(w, req)
			Ω(w.Code).Should(Equal(http.StatusOK))
			Ω(w.Body.String()).Should(matcher.EqualDiff(fmt.Sprintf(`{
  "kind": "Secret",
  "apiVersion": "v1",
  "metadata": {
    "name": "%s",
    "namespace": "%s"
  }
}`, name, namespace)))
		})

		Context("loading secrets is restricted to groups", func() {
			get := func(path, groups string) int {
				router = setupRouter(coreClient, alpha1Client, cfg, nil)
				w = httptest.NewRecorder()
				req, _ := http.NewRequest(http.MethodGet, path, http.NoBody)
				if groups != "" {
					req.Header.Set("X-Forwarded-Groups", groups)
				}
				router.ServeHTTP(w, req)
				return w.Code
			}
			BeforeEach(func() {
				cfg.GroupsHeader = "X-Forwarded-Groups"
				cfg.LoadSecretsAllowedGroups = map[string][]string{"admins": nil}
			})
			It("rejects callers outside the groups on both secret endpoints", func() {
				Ω(get("/api/secrets", "dev")).Should(Equal(http.StatusForbidden))
				Ω(get("/api/secret/ns/name", "")).Should(Equal(http.StatusForbidden))
			})
			It("allows callers in an allowed group", func() {
				alpha1Client.EXPECT().SealedSecrets("").Return(ssClient)
				ssClient.EXPECT().List(gomock.Any(), gomock.Any()).Return(&v1alpha1.SealedSecretList{}, nil)
				Ω(get("/api/secrets", "admins")).Should(Equal(http.StatusOK))
			})
			It("limits a group to its namespaces", func() {
				cfg.LoadSecretsAllowedGroups = map[string][]string{"admins": nil, "dev": {"ns-a"}}
				Ω(get("/api/secret/ns-b/name", "dev")).Should(Equal(http.StatusForbidden))

				alpha1Client.EXPECT().SealedSecrets("").Return(ssClient)
				ssClient.EXPECT().
					List(gomock.Any(), gomock.Any()).
					Return(&v1alpha1.SealedSecretList{Items: []v1alpha1.SealedSecret{
						{ObjectMeta: metav1.ObjectMeta{Namespace: "ns-a", Name: "a"}},
						{ObjectMeta: metav1.ObjectMeta{Namespace: "ns-b", Name: "b"}},
					}}, nil)
				Ω(get("/api/secrets", "dev")).Should(Equal(http.StatusOK))
				Ω(w.Body.String()).Should(ContainSubstring(`"name":"a"`))
				Ω(w.Body.String()).ShouldNot(ContainSubstring(`"name":"b"`))
			})
			It("does not restrict other endpoints", func() {
				Ω(get("/api/version", "dev")).Should(Equal(http.StatusOK))
				w = httptest.NewRecorder()
				req, _ := http.NewRequest(http.MethodPost, "/api/dencode", http.NoBody)
				router.ServeHTTP(w, req)
				Ω(w.Code).ShouldNot(Equal(http.StatusForbidden))
			})
			It("reports the caller's capability", func() {
				Ω(get("/api/capabilities", "dev")).Should(Equal(http.StatusOK))
				Ω(w.Body.String()).Should(Equal(`{"loadSecrets":false}`))
				Ω(get("/api/capabilities", "admins")).Should(Equal(http.StatusOK))
				Ω(w.Body.String()).Should(Equal(`{"loadSecrets":true}`))
			})
		})

		It("secrets endpoints are disabled", func() {
			cfg.DisableLoadSecrets = true
			router = setupRouter(coreClient, alpha1Client, cfg, nil)
			req, _ := http.NewRequest(http.MethodGet, "/api/secrets", http.NoBody)
			router.ServeHTTP(w, req)
			Ω(w.Code).Should(Equal(403))
			req, _ = http.NewRequest(http.MethodGet, "/api/secret/namespace/name", http.NoBody)
			router.ServeHTTP(w, req)
			Ω(w.Code).Should(Equal(403))
		})
	})
})
