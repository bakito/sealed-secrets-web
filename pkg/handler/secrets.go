package handler

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	ssclient "github.com/bitnami/sealed-secrets/pkg/client/clientset/versioned/typed/sealedsecrets/v1alpha1"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
	typedv1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/bakito/sealed-secrets-web/pkg/config"
)

// maxParallelLists limits the parallel requests when listing namespace by namespace with the caller's identity.
const maxParallelLists = 10

// BuildClients builds the Kubernetes clients
// This function creates two clients: one for standard Kubernetes resources and one for Sealed Secrets.
func BuildClients(
	clientConfig clientcmd.ClientConfig, // Configuration for the Kubernetes connection
	disableLoadSecrets bool, // Flag to disable loading secrets
) (typedv1.CoreV1Interface, ssclient.BitnamiV1alpha1Interface, error) {
	// If loading secrets is disabled, return empty clients
	if disableLoadSecrets {
		return nil, nil, nil
	}

	// Create client configuration from the provided config
	conf, err := clientConfig.ClientConfig()
	if err != nil {
		return nil, nil, err
	}

	// Create standard Kubernetes client for core resources (including Secrets)
	restClient, err := typedv1.NewForConfig(conf)
	if err != nil {
		return nil, nil, err
	}

	// Create specialized client for Sealed Secrets
	ssCl, err := ssclient.NewForConfig(conf)
	if err != nil {
		return nil, nil, err
	}

	return restClient, ssCl, nil
}

// SecretsHandler manages all operations for secrets.
type SecretsHandler struct {
	coreClient         typedv1.CoreV1Interface           // Client for standard Kubernetes resources
	ssclient           ssclient.BitnamiV1alpha1Interface // Client for Sealed Secrets
	nsClient           typedv1.CoreV1Interface           // Client to discover namespaces, always the app's own identity
	userClients        UserClients                       // Creates clients with the caller's token (nil: use the app's own identity)
	asUser             bool                              // Whether coreClient and ssclient use the caller's identity
	disableLoadSecrets bool                              // Flag whether secrets can be loaded
	includeNamespaces  map[string]bool                   // Map for quick checking if a namespace is included
	config             *config.Config                    // General configuration
}

// NewHandler creates a new secrets handler.
func NewHandler(
	coreClient typedv1.CoreV1Interface,
	ssCl ssclient.BitnamiV1alpha1Interface,
	userClients UserClients,
	cfg *config.Config,
) *SecretsHandler {
	// Create a map for quick lookups of included namespaces
	inMap := make(map[string]bool)
	for _, n := range cfg.IncludeNamespaces {
		inMap[n] = true
	}

	// Create and return the new handler
	return &SecretsHandler{
		ssclient:           ssCl,
		coreClient:         coreClient,
		nsClient:           coreClient,
		userClients:        userClients,
		disableLoadSecrets: cfg.DisableLoadSecrets,
		includeNamespaces:  inMap,
		config:             cfg,
	}
}

// forCaller returns the handler to load secrets for the caller: with the caller's identity if configured,
// otherwise with the identity of the app.
func (h *SecretsHandler) forCaller(header http.Header) (*SecretsHandler, error) {
	if h.config.UserTokenHeader == "" {
		return h, nil
	}
	if h.userClients == nil {
		return nil, errors.New("clients for the caller's token are not available")
	}
	coreClient, ssCl, err := h.userClients(h.config.UserToken(header))
	if err != nil {
		return nil, err
	}
	user := *h
	user.coreClient = coreClient
	user.ssclient = ssCl
	user.asUser = true
	return &user, nil
}

// errorStatus returns the http status for an error while loading secrets.
func (h *SecretsHandler) errorStatus(err error) int {
	if h.asUser {
		switch {
		case apierrors.IsUnauthorized(err):
			return http.StatusUnauthorized
		case apierrors.IsForbidden(err):
			return http.StatusForbidden
		}
	}
	return http.StatusInternalServerError
}

// NamespacesMatch checks if a namespace is allowed according to the filter rules.
func (h *SecretsHandler) NamespacesMatch(namespaces []string) map[string]bool {
	matchedNamespaces := make(map[string]bool)
	// If regular expressions should be used for filtering
	if h.config.UseRegex {
		// Process inclusion rules with RegEx
		if len(h.config.IncludeNamespacesRegex) > 0 {
			for _, r := range h.config.IncludeNamespacesRegex {
				// Check all namespaces and include those matching the RegEx
				for _, ns := range namespaces {
					matched := r.FindString(ns) == ns
					if matched {
						matchedNamespaces[ns] = true
					}
				}
			}
		} else {
			// If no inclusion rules, use all namespaces
			for _, ns := range namespaces {
				matchedNamespaces[ns] = true
			}
		}

		// Process exclusion rules with RegEx
		for _, r := range h.config.ExcludeNamespacesRegex {
			// Remove namespaces that match the exclusion RegEx
			for ns := range matchedNamespaces {
				matched := r.FindString(ns) == ns
				if matched {
					// Remove the element from the slice (without preserving order)
					matchedNamespaces[ns] = false
				}
			}
		}
	} else {
		// Direct string comparisons for filtering (without RegEx)

		// Add all explicitly included namespaces
		for _, ns := range h.config.IncludeNamespaces {
			matchedNamespaces[ns] = true
		}

		// Apply exclusion logic
		if len(h.config.ExcludeNamespaces) > 0 {
			// If no inclusion rules are defined, use all available namespaces
			if len(h.config.IncludeNamespaces) < 1 {
				for _, ns := range namespaces {
					matchedNamespaces[ns] = true
				}
			}

			// Remove namespaces that are in the exclusion list
			for _, exc := range h.config.ExcludeNamespaces {
				if _, exists := matchedNamespaces[exc]; exists {
					matchedNamespaces[exc] = false
				}
			}
		}
	}
	return matchedNamespaces
}

// list returns a list of all secrets that match the filter criteria.
func (h *SecretsHandler) list(ctx context.Context) ([]Secret, error) {
	var secrets []Secret

	// If loading secrets is disabled, return an empty list
	if h.disableLoadSecrets {
		return secrets, nil
	}

	// If namespace filters are defined (inclusion or exclusion)
	if len(h.config.ExcludeNamespaces) > 0 || len(h.config.IncludeNamespaces) > 0 {
		// Exclusion always takes precedence over inclusion
		var nsNameList []string

		// If no inclusion rules are defined, gather all available namespaces
		if len(h.config.IncludeNamespaces) == 0 || h.config.UseRegex {
			var err error
			if nsNameList, err = h.allNamespaces(ctx); err != nil {
				return nil, err
			}
		} else {
			nsNameList = h.config.IncludeNamespaces
		}

		matchedNamespaces := h.NamespacesMatch(nsNameList)

		// Get secrets for all matching namespaces
		var namespaces []string
		for ns, v := range matchedNamespaces {
			if v {
				namespaces = append(namespaces, ns)
			}
		}
		list, err := h.listForNamespaces(ctx, namespaces)
		if err != nil {
			return nil, err
		}
		secrets = append(secrets, list...)
	} else {
		// If no filters are specified, list all secrets in all namespaces
		// Empty string ("") means "all namespaces"
		list, err := h.listForNamespace(ctx, "")
		if h.asUser && apierrors.IsForbidden(err) {
			// The caller may not list all namespaces at once, but may have access to some of them
			var namespaces []string
			if namespaces, err = h.allNamespaces(ctx); err == nil {
				list, err = h.listForNamespaces(ctx, namespaces)
			}
		}
		if err != nil {
			return nil, err
		}
		secrets = append(secrets, list...)
	}

	// Sort secrets: first by namespace, then by name
	slices.SortFunc(secrets, func(i, j Secret) int {
		cmp := strings.Compare(i.Namespace, j.Namespace)
		if cmp != 0 {
			return cmp
		}
		return strings.Compare(i.Name, j.Name)
	})

	return secrets, nil
}

// allNamespaces returns the names of all namespaces. They are read with the identity of the app, as callers with access
// to single namespaces usually may not list them.
func (h *SecretsHandler) allNamespaces(ctx context.Context) ([]string, error) {
	nsList, err := h.nsClient.Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		// Not the caller's fault: hide the api status, so it is not reported as missing permission of the caller
		return nil, fmt.Errorf("could not list namespaces: %s", err.Error())
	}
	names := make([]string, 0, len(nsList.Items))
	for _, namespace := range nsList.Items {
		names = append(names, namespace.Name)
	}
	return names, nil
}

// listForNamespaces retrieves the Sealed Secrets of the given namespaces. With the caller's identity, namespaces the
// caller has no access to are skipped.
func (h *SecretsHandler) listForNamespaces(ctx context.Context, namespaces []string) ([]Secret, error) {
	lists := make([][]Secret, len(namespaces))
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(1)
	if h.asUser {
		g.SetLimit(maxParallelLists)
	}
	for i, ns := range namespaces {
		g.Go(func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			list, err := h.listForNamespace(ctx, ns)
			if h.asUser && apierrors.IsForbidden(err) {
				return nil
			}
			lists[i] = list
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return slices.Concat(lists...), nil
}

// listForNamespace retrieves all Sealed Secrets in a specific namespace.
func (h *SecretsHandler) listForNamespace(ctx context.Context, ns string) ([]Secret, error) {
	var secrets []Secret

	// API call to retrieve all SealedSecrets in the specified namespace
	// Empty string ("") means "all namespaces"
	ssList, err := h.ssclient.SealedSecrets(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	// Convert SealedSecrets to the simpler Secret structure
	for _, item := range ssList.Items {
		secret := Secret{
			Namespace: item.Namespace,
			Name:      item.Name,
		}

		// Extract synced status from conditions
		if item.Status != nil && len(item.Status.Conditions) > 0 {
			// Find the "Synced" condition
			for _, condition := range item.Status.Conditions {
				if condition.Type == "Synced" {
					synced := condition.Status == corev1.ConditionTrue
					secret.Synced = &synced
					secret.Message = condition.Message
					break
				}
			}
		}

		// Only add secrets that match the filter criteria
		if h.config.ShowOnlySyncedSecrets {
			// If filtering is enabled, only show synced secrets
			if secret.Synced != nil && *secret.Synced {
				secrets = append(secrets, secret)
			}
		} else {
			// Show all secrets
			secrets = append(secrets, secret)
		}
	}
	return secrets, nil
}

// ErrLoadSecretsDisabled is returned when a secret is requested although loading secrets is disabled.
var ErrLoadSecretsDisabled = errors.New("loading secrets is disabled")

// GetSecret returns a single secret by namespace and name.
func (h *SecretsHandler) GetSecret(ctx context.Context, namespace, name string) (*corev1.Secret, error) {
	// If loading secrets is disabled, return an error
	if h.disableLoadSecrets {
		return nil, ErrLoadSecretsDisabled
	}

	// Check if the namespace is allowed according to the filter rules
	if len(h.config.ExcludeNamespaces) > 0 || len(h.config.IncludeNamespaces) > 0 {
		namespaces := h.NamespacesMatch([]string{namespace})
		if !namespaces[namespace] {
			return nil, fmt.Errorf("namespace '%s' is not allowed", namespace)
		}
	}

	// Retrieve the secret from the Kubernetes cluster
	secret, err := h.coreClient.Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}

	// Clean up secret metadata (remove unnecessary fields)
	secret.TypeMeta = metav1.TypeMeta{
		APIVersion: "v1",
		Kind:       "Secret",
	}
	secret.ManagedFields = nil
	secret.OwnerReferences = nil
	secret.CreationTimestamp = metav1.Time{}
	secret.ResourceVersion = ""
	secret.UID = ""

	return secret, nil
}

// AllSecrets is an HTTP handler that returns a list of all available secrets.
func (h *SecretsHandler) AllSecrets(c *gin.Context) {
	// If loading secrets is disabled, return an error
	if h.disableLoadSecrets {
		c.JSON(http.StatusForbidden, gin.H{"error": "Loading secrets is disabled"})
		return
	}

	// Use the identity of the caller, if configured
	caller, err := h.forCaller(c.Request.Header)
	if err != nil {
		log.Printf("Error in %s: %v\n", Sanitize(c.FullPath()), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Retrieve secrets
	sec, err := caller.list(c.Request.Context())
	if err != nil {
		// Log error and return it to the client
		log.Printf("Error in %s: %v\n", Sanitize(c.FullPath()), err)
		c.JSON(caller.errorStatus(err), gin.H{"error": err.Error()})
		return
	}

	// Only show secrets from the namespaces the caller may load
	if access := h.config.LoadAccess(c.Request.Header); !access.All {
		sec = slices.DeleteFunc(sec, func(s Secret) bool { return !access.Allows(s.Namespace) })
	}

	// Successful response with the list of secrets
	c.JSON(http.StatusOK, gin.H{"secrets": sec})
}

// Secret is an HTTP handler that returns a single secret.
func (h *SecretsHandler) Secret(c *gin.Context) {
	// Determine the response format (JSON or YAML)
	contentType, outputFormat, done := NegotiateFormat(c)
	if done {
		return // If the format is not supported, an error response was already sent
	}

	// If loading secrets is disabled, return an error
	if h.disableLoadSecrets {
		c.JSON(http.StatusForbidden, gin.H{"error": "Loading secrets is disabled"})
		return
	}

	// Extract and sanitize parameters from the request
	namespace := Sanitize(c.Param("namespace"))
	name := Sanitize(c.Param("name"))

	// Use the identity of the caller, if configured
	caller, err := h.forCaller(c.Request.Header)
	if err != nil {
		log.Printf("Error in %s: %v\n", Sanitize(c.FullPath()), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Retrieve the secret
	secret, err := caller.GetSecret(c.Request.Context(), namespace, name)
	if err != nil {
		// Log error and return it to the client
		log.Printf("Error in %s: %v\n", Sanitize(c.FullPath()), err)
		c.JSON(caller.errorStatus(err), gin.H{"error": err.Error()})
		return
	}

	// Encode the secret in the desired format
	encode, err := encodeSecret(secret, outputFormat)
	if err != nil {
		// Log encoding error and return it
		log.Printf("Error in %s: %v\n", Sanitize(c.FullPath()), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Successful response with the encoded secret
	c.Data(http.StatusOK, contentType, encode)
}

// encodeSecret encodes a Secret object into the specified format (JSON or YAML).
func encodeSecret(secret *corev1.Secret, outputFormat string) ([]byte, error) {
	var contentType string

	// Determine content type based on the desired output format
	switch strings.ToLower(outputFormat) {
	case "json", "":
		contentType = runtime.ContentTypeJSON
	case "yaml":
		contentType = runtime.ContentTypeYAML
	default:
		return nil, fmt.Errorf("unsupported output format: %s", outputFormat)
	}

	// Get serializer for the desired format
	info, ok := runtime.SerializerInfoForMediaType(scheme.Codecs.SupportedMediaTypes(), contentType)
	if !ok {
		return nil, fmt.Errorf("unsupported output format: %s", outputFormat)
	}

	// Use "pretty" serializer if available, otherwise use standard serializer
	prettyEncoder := info.PrettySerializer
	if prettyEncoder == nil {
		prettyEncoder = info.Serializer
	}

	// Create encoder for the API version
	encoder := scheme.Codecs.EncoderForVersion(prettyEncoder, schema.GroupVersion{Group: "", Version: "v1"})

	// Encode and return the secret
	return runtime.Encode(encoder, secret)
}

// Secret represents the basic data of a Kubernetes Secret.
type Secret struct {
	Namespace string `json:"namespace"         yaml:"namespace"`         // Namespace where the secret is located
	Name      string `json:"name"              yaml:"name"`              // Name of the secret
	Synced    *bool  `json:"synced,omitempty"  yaml:"synced,omitempty"`  // Whether the SealedSecret has been successfully synced (nil if status unknown)
	Message   string `json:"message,omitempty" yaml:"message,omitempty"` // Status message from the SealedSecret condition
}
