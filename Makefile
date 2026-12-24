# Include toolbox tasks
include ./.toolbox.mk

lint: tb.golangci-lint
	$(TB_GOLANGCI_LINT) run --fix

lint-ci: tb.golangci-lint
	$(TB_GOLANGCI_LINT) run

# Run go mod tidy
tidy:
	go mod tidy

# Run tests
test: mocks tidy helm-lint test-cover
# Run coverage tests
test-cover: tb.ginkgo
	$(TB_GINKGO) --cover ./...

test-npm: test-npm-ci test-npm-audit test-npm-run

test-npm-ci:
	npm ci --prefix frontend-tests

test-npm-audit:
	npm audit --prefix frontend-tests

test-npm-audit-fix:
	npm audit fix --prefix frontend-tests

test-npm-run:
	npm test --prefix frontend-tests

release: tb.goreleaser tb.semver
	@version=$$($(TB_SEMVER)); \
	git tag -s $$version -m"Release $$version"; \
	git push origin $$version
	$(TB_GORELEASER) --clean

test-release: tb.goreleaser
	$(TB_GORELEASER) --skip=publish --snapshot --clean

check-vulnerabilities:
	go run golang.org/x/vuln/cmd/govulncheck@latest -show verbose,color ./...

mocks: tb.mockgen
	$(TB_MOCKGEN) -destination pkg/mocks/core/mock.go     --package core     k8s.io/client-go/kubernetes/typed/core/v1 CoreV1Interface,SecretInterface
	$(TB_MOCKGEN) -destination pkg/mocks/ssclient/mock.go --package ssclient github.com/bitnami/sealed-secrets/pkg/client/clientset/versioned/typed/sealedsecrets/v1alpha1 BitnamiV1alpha1Interface,SealedSecretInterface
	$(TB_MOCKGEN) -destination pkg/mocks/seal/mock.go --package seal github.com/bakito/sealed-secrets-web/pkg/seal Sealer

build:
	podman build --platform linux/amd64 --build-arg VERSION=dev --build-arg BUILD=dev -t sealed-secrets-web .

build-arm:
	podman build --platform linux/arm64 --build-arg VERSION=dev --build-arg BUILD=dev -t sealed-secrets-web .

helm-docs: tb.helm-docs
	@$(TB_HELM_DOCS)

# Detect OS
OS := $(shell uname)

# Define the sed command based on OS
SED := $(if $(filter Darwin, $(OS)), sed -i "", sed -i)

update-chart-version: tb.semver
	@version=$$($(TB_SEMVER) -next); \
	versionNum=$$($(TB_SEMVER) -next -numeric); \
	$(SED) "s/^version:.*$$/version: $${versionNum}/"    ./chart/Chart.yaml; \
	$(SED) "s/^appVersion:.*$$/appVersion: $${version}/" ./chart/Chart.yaml

helm-lint: helm-docs
	helm lint ./chart

helm-template:
	helm template ./chart -n sealed-secrets-web
	@echo "#######################"
	helm template ./chart -n sealed-secrets-web --set disableLoadSecrets=true --set sealedSecrets.serviceName=

helm-chainsaw:
	./testdata/e2e/chainsaw/run.sh

# Local kind cluster with dex login: loading secrets is restricted with loadSecretsAllowedGroups
.PHONY: local-run
local-run:
	DEX_VALUES=values.yaml ./run-local.sh

# Local kind cluster with dex login: secrets are loaded with the token of the user (cluster RBAC)
.PHONY: local-run-user-token
local-run-user-token:
	DEX_VALUES=values-user-token.yaml ./run-local.sh

# Run the dex e2e tests against 'make local-run'
.PHONY: local-test
local-test:
	./testdata/e2e/runTestDex.sh groups

# Run the dex e2e tests against 'make local-run-user-token'
.PHONY: local-test-user-token
local-test-user-token:
	./testdata/e2e/runTestDex.sh user-token

# Delete the local kind cluster and the generated files
.PHONY: local-cleanup
local-cleanup:
	./cleanup-local.sh
