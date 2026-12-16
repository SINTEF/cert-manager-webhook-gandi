GO ?= $(shell which go)
OS ?= $(shell $(GO) env GOOS)
ARCH ?= $(shell $(GO) env GOARCH)

IMAGE_NAME := "ghcr.io/sintef/cert-manager-webhook-gandi"
IMAGE_TAG := "0.6.1"

OUT := $(shell pwd)/_out

CHART_DIR := charts/cert-manager-webhook-gandi

## Location to install test tools to
LOCALBIN ?= $(shell pwd)/bin

## Unit tests only, no Kubernetes or Gandi access needed.
.PHONY: unit
unit:
	$(GO) vet ./...
	$(GO) test ./...

## cert-manager conformance suite: runs a local etcd and kube-apiserver
## (envtest) and talks to the real Gandi API. Needs TEST_ZONE_NAME and
## testdata/gandi/ to be set up, see README.md.
.PHONY: test
test: setup-envtest
	TEST_ASSET_ETCD=$(ENVTEST_ASSETS)/etcd \
	TEST_ASSET_KUBE_APISERVER=$(ENVTEST_ASSETS)/kube-apiserver \
	TEST_ASSET_KUBECTL=$(ENVTEST_ASSETS)/kubectl \
	$(GO) test -v -tags integration .

.PHONY: clean
clean:
	chmod -R u+w $(LOCALBIN) $(OUT) 2>/dev/null || true
	rm -rf $(LOCALBIN) $(OUT) _test

## The Go version used for the build is the GO_VERSION default in the Dockerfile.
.PHONY: build
build:
	docker buildx build --target=image --platform=linux/$(ARCH) --output=type=docker,name=$(IMAGE_NAME):$(IMAGE_TAG) --tag=$(IMAGE_NAME):latest .

.PHONY: rendered-manifest.yaml
rendered-manifest.yaml:
	mkdir -p "$(OUT)"
	helm template \
	    --set image.repository=$(IMAGE_NAME) \
	    --set image.tag=$(IMAGE_TAG) \
	    $(CHART_DIR) > "$(OUT)/rendered-manifest.yaml"

## envtest binaries (etcd, kube-apiserver, kubectl), as in cert-manager/webhook-example.
## Versions follow go.mod: controller-runtime for the setup-envtest tool,
## k8s.io/api for the Kubernetes binaries.

ENVTEST ?= $(LOCALBIN)/setup-envtest

ENVTEST_VERSION ?= $(shell v='$(call gomodver,sigs.k8s.io/controller-runtime)'; \
  [ -n "$$v" ] || { echo "Set ENVTEST_VERSION manually (controller-runtime replace has no tag)" >&2; exit 1; }; \
  printf '%s\n' "$$v" | sed -E 's/^v?([0-9]+)\.([0-9]+).*/release-\1.\2/')

ENVTEST_K8S_VERSION ?= $(shell v='$(call gomodver,k8s.io/api)'; \
  [ -n "$$v" ] || { echo "Set ENVTEST_K8S_VERSION manually (k8s.io/api replace has no tag)" >&2; exit 1; }; \
  printf '%s\n' "$$v" | sed -E 's/^v?[0-9]+\.([0-9]+).*/1.\1/')

ENVTEST_ASSETS = $(shell "$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path)

$(LOCALBIN):
	mkdir -p "$(LOCALBIN)"

.PHONY: setup-envtest
setup-envtest: envtest
	@echo "Setting up envtest binaries for Kubernetes version $(ENVTEST_K8S_VERSION)..."
	@"$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path >/dev/null || { \
		echo "Error: Failed to set up envtest binaries for version $(ENVTEST_K8S_VERSION)."; \
		exit 1; \
	}

.PHONY: envtest
envtest: $(ENVTEST)
$(ENVTEST): | $(LOCALBIN)
	$(call go-install-tool,$(ENVTEST),sigs.k8s.io/controller-runtime/tools/setup-envtest,$(ENVTEST_VERSION))

# go-install-tool will 'go install' any package with custom target and name of binary, if it doesn't exist
# $1 - target path with name of binary
# $2 - package url which can be installed
# $3 - specific version of package
define go-install-tool
@[ -f "$(1)-$(3)" ] && [ "$$(readlink -- "$(1)" 2>/dev/null)" = "$(1)-$(3)" ] || { \
set -e; \
package=$(2)@$(3) ;\
echo "Downloading $${package}" ;\
rm -f "$(1)" ;\
GOBIN="$(LOCALBIN)" $(GO) install $${package} ;\
mv "$(LOCALBIN)/$$(basename "$(1)")" "$(1)-$(3)" ;\
} ;\
ln -sf "$$(realpath "$(1)-$(3)")" "$(1)"
endef

define gomodver
$(shell $(GO) list -m -f '{{if .Replace}}{{.Replace.Version}}{{else}}{{.Version}}{{end}}' $(1) 2>/dev/null)
endef
