package handler

import (
	"errors"
	"net/http"

	ssclient "github.com/bitnami/sealed-secrets/pkg/client/clientset/versioned/typed/sealedsecrets/v1alpha1"
	typedv1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/transport"

	"github.com/bakito/sealed-secrets-web/pkg/config"
)

// UserClients creates Kubernetes clients that authenticate with the token of a caller.
type UserClients func(token string) (typedv1.CoreV1Interface, ssclient.BitnamiV1alpha1Interface, error)

// BuildUserClients returns the factory for clients using the caller's token, or nil if secrets are not loaded with it.
func BuildUserClients(clientConfig clientcmd.ClientConfig, cfg *config.Config) (UserClients, error) {
	if cfg.DisableLoadSecrets || cfg.UserTokenHeader == "" {
		return nil, nil
	}

	conf, err := clientConfig.ClientConfig()
	if err != nil {
		return nil, err
	}

	// Drop all credentials of the app (service account token, client certificates): only the caller's token may be used
	conf = rest.AnonymousClientConfig(conf)
	// The clients live for one request and list namespace by namespace; the default client side limit would stall this
	conf.QPS = -1

	// Shared by all callers to reuse connections; it carries no credentials
	base, err := rest.TransportFor(conf)
	if err != nil {
		return nil, err
	}

	return func(token string) (typedv1.CoreV1Interface, ssclient.BitnamiV1alpha1Interface, error) {
		if token == "" {
			return nil, nil, errors.New("the caller's token is missing")
		}
		httpClient := &http.Client{Transport: transport.NewBearerAuthRoundTripper(token, base), Timeout: conf.Timeout}

		coreClient, err := typedv1.NewForConfigAndClient(conf, httpClient)
		if err != nil {
			return nil, nil, err
		}
		ssCl, err := ssclient.NewForConfigAndClient(conf, httpClient)
		if err != nil {
			return nil, nil, err
		}
		return coreClient, ssCl, nil
	}, nil
}
