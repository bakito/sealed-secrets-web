[![end-2-end Helm Chart Tests](https://github.com/bakito/sealed-secrets-web/actions/workflows/e2e.yaml/badge.svg)](https://github.com/bakito/sealed-secrets-web/actions/workflows/e2e.yaml)
[![Coverage Status](https://coveralls.io/repos/github/bakito/sealed-secrets-web/badge.svg?branch=main&service=github)](https://coveralls.io/github/bakito/sealed-secrets-web?branch=main)

<div align="center">
  <img src="./assets/logo.png" />
  <br><br>

A web interface for [Sealed Secrets](https://github.com/bitnami/sealed-secrets) by Bitnami.

  <img src="./assets/example1.png" width="100%" />
  <img src="./assets/example2.png" width="100%" />
</div>

**Sealed Secrets Web** is a web interface for [Sealed Secrets](https://github.com/bitnami/sealed-secrets) by
Bitnami. The web interface let you encode, decode the keys in the `data` field of a secret, load existing Sealed Secrets
and create Sealed Secrets. Under the hood it uses Sealed Secrets service API to encrypt your secrets. The web interface
should be installed to your Kubernetes cluster, so your developers do not need access to
your cluster via kubectl.

- **Encode:** Base64 encodes each key in the `stringData` field in a secret.
- **Decode:** Base64 decodes each key in the `data` field in a secret.
- **Secrets:** Returns a list of all Sealed Secrets in all namespaces. With a click on the Sealed Secret the decrypted
  Kubernetes secret is loaded.
- **Seal:** Encrypt a Kubernetes secret and creates the Sealed Secret.
- **Validate:** Validate a Sealed Secret.

## Installation

**sealed-secrets-web** can be installed via our Helm chart:

```sh
helm repo add bakito https://charts.bakito.net
helm repo update

helm upgrade --install sealed-secrets-web bakito/sealed-secrets-web
```

To modify the settings for Sealed Secrets you can modify the arguments for the Docker image with the `--set` flag. For
example you can set a different `controller-name` during the installation with the following command:

```sh
helm upgrade --install sealed-secrets-web bakito/sealed-secrets-web \
  --set sealedSecrets.namespace=sealed-secrets \
  --set sealedSecrets.serviceName=sealed-secrets

```

or if you want to disable ability to load existing secrets, and use the tool purelly to seal new ones you can use:

```sh
helm upgrade --install sealed-secrets-web bakito/sealed-secrets-web \
  --set disableLoadSecrets=true
```

#### Restrict loading of existing secrets to groups

With `disableLoadSecrets=false`, everyone who can reach the app can list and read secrets. Use
`loadSecretsAllowedGroups` to limit this to certain groups. Everyone can still seal, encode/decode and validate.

```yaml
# values.yaml
disableLoadSecrets: false
loadSecretsAllowedGroups:
  platform-admins: []            # all namespaces
  team-foo: [foo, foo-staging]   # only these namespaces
groupsHeader: X-Auth-Request-Groups
```

> **Security:** the app does not authenticate anyone and trusts the groups it receives. It must be reachable **only**
> through an auth proxy that overwrites or strips the groups or token header on every request. Otherwise any client can
> send the header itself. Also block direct access to the pod, e.g. with a NetworkPolicy.

To let Kubernetes RBAC decide instead, see
[Load existing secrets with the permissions of the user](#load-existing-secrets-with-the-permissions-of-the-user).

```mermaid
flowchart LR
    U["Browser"] -->|"login (OIDC)"| P["Auth proxy<br/>(oauth2-proxy / ingress)"]
    P -->|"groups header<br/>or token"| A["sealed-secrets-web"]
    A -->|"allowed group"| S["Load secrets"]
    A -->|"other / no group"| D["403"]
```

**Rules**

- An empty namespace list means all namespaces. The namespaces of several groups add up.
- Group names must match exactly (case-sensitive).
- Callers without an allowed group get `403` and do not see the "Secrets" button.
- Callers limited to namespaces only see secrets from those, and get `403` for others.
- `disableLoadSecrets=true` disables loading for everyone.

**Where the groups come from**

- **Header (default):** the proxy sends a comma separated list in `groupsHeader`. For oauth2-proxy with ingress-nginx,
  use `--set-xauthrequest` and the annotation
  `nginx.ingress.kubernetes.io/auth-response-headers: X-Auth-Request-Groups`.
- **Token:** set `groupsTokenHeader` to read the groups from a JWT; `groupsHeader` is then ignored. For oauth2-proxy, use
  `--pass-authorization-header` with `groupsTokenHeader: Authorization`. The app does **not** verify the token signature.

**Settings** (the config file uses the same names as the Helm values)

| Helm value                 | Flag                            | Default              | Description                                                   |
|----------------------------|---------------------------------|----------------------|---------------------------------------------------------------|
| `loadSecretsAllowedGroups` | `--load-secrets-allowed-groups` | none (everyone)      | Allowed groups and their namespaces                           |
| `groupsHeader`             | `--groups-header`               | `X-Forwarded-Groups` | Header with the groups                                        |
| `groupsTokenHeader`        | `--groups-token-header`         | none                 | Header with the JWT                                           |
| `groupsClaim`              | `--groups-claim`                | `groups`             | Token claim: JSON array or comma separated string, not nested |

Flag format for groups: `--load-secrets-allowed-groups=platform-admins,team-foo=foo:foo-staging`

#### Load existing secrets with the permissions of the user

With `disableLoadSecrets=false`, existing secrets are read with the service account of the app. Use `userTokenHeader` to
read them with the token of the logged-in user instead, so **Kubernetes RBAC decides** which secrets a user can list and
read. Everyone can still seal, encode/decode and validate.

```yaml
# values.yaml
disableLoadSecrets: false
userTokenHeader: Authorization
```

> **Security:** the API server verifies the token, so a forged token gives no access to secrets. The app itself still does
> not authenticate anyone: keep it behind the auth proxy, and block direct access to the pod, e.g. with a NetworkPolicy.

If your API server does not trust the OIDC provider, see
[Restrict loading of existing secrets to groups](#restrict-loading-of-existing-secrets-to-groups).

```mermaid
flowchart LR
    U["Browser"] -->|"login (OIDC)"| P["Auth proxy<br/>(oauth2-proxy / ingress)"]
    P -->|"user's token"| A["sealed-secrets-web"]
    A -->|"user's token:<br/>list / read secrets"| K["Kubernetes API server<br/>(verifies token, applies RBAC)"]
    A -->|"service account:<br/>list namespaces"| K
```

**Rules**

- Callers without a token get `403` and do not see the "Secrets" button. The app never falls back to its service account.
- Callers with a token the API server rejects (e.g. expired) get `401`.
- Callers limited to namespaces only see secrets from those, and get `403` for others.
- If `loadSecretsAllowedGroups` is set, it applies in addition: callers need an allowed group and the RBAC permission.
- `disableLoadSecrets=true` disables loading for everyone.

**Where the token comes from**

- **ID token (recommended):** for oauth2-proxy, use `--pass-authorization-header` with `userTokenHeader: Authorization`.
  Set `--cookie-refresh` to less than the token lifetime, otherwise loading fails with `401` once the token expired.
- **Access token:** for oauth2-proxy, use `--pass-access-token` with `userTokenHeader: X-Forwarded-Access-Token`. This
  only works if the access token is a JWT with the issuer and audience the API server expects.

The API server must
[trust the same OIDC provider](https://kubernetes.io/docs/reference/access-authn-authz/authentication/#openid-connect-tokens)
and accept the client ID (audience) of the auth proxy.

**Permissions**

- **Users** need `list` on `sealedsecrets` (`bitnami.com`) and `get` on `secrets`. The default roles `view` and `edit` do
  not cover sealed secrets on their own. This adds them to `edit` and `admin`:

  ```yaml
  apiVersion: rbac.authorization.k8s.io/v1
  kind: ClusterRole
  metadata:
    name: sealedsecrets-edit
    labels:
      rbac.authorization.k8s.io/aggregate-to-edit: "true"
  rules:
    - apiGroups: [bitnami.com]
      resources: [sealedsecrets]
      verbs: [get, list]
  ```

- **The service account** no longer gets access to `secrets` and `sealedsecrets` from the Helm chart, only `list` on
  `namespaces` (not with `includeLocalNamespaceOnly=true`). It needs no `impersonate` permission, as the token is passed
  through to the API server.

For users who may not list sealed secrets cluster-wide, the app requests each namespace separately. This takes longer on
clusters with many namespaces; `includeNamespaces` (flag or config file) limits the namespaces to check.

**Settings** (the config file uses the same names as the Helm values)

| Helm value        | Flag                  | Default                    | Description                  |
|-------------------|-----------------------|----------------------------|------------------------------|
| `userTokenHeader` | `--user-token-header` | none (use service account) | Header with the user's token |

To render templates locally:

```sh
cd chart
helm template . -f values.yaml
```

You can check helm values available at https://github.com/bakito/sealed-secrets-web/blob/main/chart/values.yaml
Also, check available application options
at https://github.com/bakito/sealed-secrets-web/blob/main/pkg/config/types.go#L14-L22

## Api Usage

### Get current certificate

```bash
curl --request GET 'https://<SEALED_SECRETS_WEB_BASE_URL>/api/certificate'
```

### Seal a secret using servers certificate

#### having sealed secret as yaml output

```bash
curl --request POST 'https://<SEALED_SECRETS_WEB_BASE_URL>/api/kubeseal' \
  --header 'Accept: application/yaml' \
  --data-binary '@stringData.yaml'
```

#### having sealed secret as json output

```bash
curl --request POST 'https://<SEALED_SECRETS_WEB_BASE_URL>/api/kubeseal' \
  --header 'Accept: application/json' \
  --data-binary '@stringData.yaml'
```

#### sealing one value with default scope

```bash
curl -request POST 'https://<SEALED_SECRETS_WEB_BASE_URL>/api/raw' \
     --header 'Content-Type: application/json' \
     --data '{ "name": "mysecretname", "namespace": "mysecretnamespace", "value": "value to seal" }'
```

### Validate sealed secret

> **_NOTE:_**  Validate is only available when using cluster internal api (e.g. certURL not set)
> see [bitnami-labs/sealed-secrets](https://github.com/bitnami/sealed-secrets/issues/1208)

```bash
curl --request POST 'https://<SEALED_SECRETS_WEB_BASE_URL>/api/validate' \
  --header 'Accept: application/yaml' \
  --data-binary '@stringData.yaml'
```

## Development

For development, we are using a local Kubernetes cluster using kind. The script creates the cluster with
[dex](https://dexidp.io) as OIDC authentication provider, installs **Sealed Secrets** using Helm, builds
**Sealed Secrets Web** from your working tree and installs it behind an
[oauth2-proxy](https://oauth2-proxy.github.io/oauth2-proxy/). Run it again to rebuild and redeploy:

```sh
make local-run              # loading is restricted with loadSecretsAllowedGroups
make local-run-user-token   # secrets are loaded with the token of the user (userTokenHeader)
```

Both use the same cluster, so you can switch between the modes by running the other one.

- http://localhost:4180 Sealed Secrets Web with dex login
- http://localhost:8080 Sealed Secrets Web directly, without proxy / login

| User                | Password   | Group    | Cluster (RBAC) | Sealed Secrets Web                  |
|---------------------|------------|----------|----------------|-------------------------------------|
| `alice@example.com` | `password` | `admins` | cluster-admin  | load secrets of all namespaces      |
| `bob@example.com`   | `password` | `users`  | view, edit in namespace `bobs-domain` | load secrets of namespace `bobs-domain` |

- `./testdata/e2e/dex/kubectl.sh alice auth whoami` runs kubectl as a dex user
- `./testdata/e2e/dex/token.sh bob` prints an ID token, e.g. for `curl -H "Authorization: Bearer ..."`
- `make local-test` or `make local-test-user-token` runs the e2e tests against the active mode

The issuer `https://dex.127.0.0.1.nip.io:5556/dex` needs a DNS resolver that answers `nip.io` names with `127.0.0.1`
(some routers block this as DNS rebinding).

### Cleanup

```bash
make local-cleanup
```

This deletes the kind cluster `e2e` (dex, oauth2-proxy, sealed-secrets and sealed-secrets-web run inside it), the
generated certificates in `testdata/e2e/dex/.certs` and the kubeconfig users created by `kubectl.sh`. The `kind-e2e`
context is removed with the cluster; switch back to your previous one with `kubectl config use-context <name>`.

## Traefik

This section is about using sealed-secrets-web with Traefik ingress controller.

Traefik does not by default strip the path when forwarding to application. If your path is `localhost/seal`, then your route will be parsed by Traefik and your application will be accessed at `/seal`, not `/`.

To configure Traefik correctly, apply the following resource:

```bash
$ cat << EOF > traefik-strip-prefix-middleware.yaml
apiVersion: traefik.containo.us/v1alpha1
kind: Middleware
metadata:
  name: strip-prefix
  namespace: kube-system # can be anything, but needs ingress.metadata.annotations spec: traefik.ingress.kubernetes.io/router.middlewares: namespace-strip-prefix@kubernetescrd
spec:
  stripPrefixRegex:
    regex:
    - ^/[^/]+
EOF

$ kubectl apply -f traefik-strip-prefix-middleware.yaml
```

Next, in your `values.yaml`, adapt the following to your host:

```yaml
ingress:
  enabled: true
  className: traefik
  hosts:
  - host: your.host
    paths:
    - path: /seal
      pathType: ImplementationSpecific
  annotations:
    traefik.ingress.kubernetes.io/router.middlewares: kube-system-strip-prefix@kubernetescrd

sealedSecrets:
  certURL: https://your.host/v1/cert.pem

webLogs: true
webContext: /seal
```
