.PHONY: build test vet run docker image animations chart-lint chart-template chart-check \
	lint fmt-check staticcheck vuln workflows

# Pinned linter/tool versions. CI runs the same commands, so a version bump here
# is a version bump in the pipeline.
GOLANGCI_VERSION ?= v2.15.0
GOVULNCHECK_VERSION ?= v1.10.0
ACTIONLINT_VERSION ?= v1.7.7

build:
	go build -o bin/displayd ./cmd/displayd

test:
	go test ./...

vet:
	go vet ./...

# Everything CI checks before it builds: formatting, vet, static analysis,
# known-vulnerability scan and workflow syntax. Dockerfile (hadolint) and
# tools/pixelframes (ruff) are linted by separate CI jobs.
lint: fmt-check vet staticcheck vuln workflows

fmt-check:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then \
		echo "gofmt would change:"; echo "$$out"; exit 1; fi

staticcheck:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION) run ./...

vuln:
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

workflows:
	go run github.com/rhysd/actionlint/cmd/actionlint@$(ACTIONLINT_VERSION)

# Run against a local copy of the example config.
run:
	DISPLAYS_CONFIG=config.example.json DISPLAYS_TRANSIT_KEY=$${DISPLAYS_TRANSIT_KEY:-TEST} go run ./cmd/displayd -listen :8080

CHART := deploy/helm/displays
CHART_VALUES := $(CHART)/examples/hcf-values.yaml

chart-lint:
	helm lint $(CHART) -f $(CHART_VALUES)

chart-template:
	helm template displays $(CHART) -n displays -f $(CHART_VALUES)

# Lint, kubeconform the rendered manifests, and run the chart render tests
# (rendered config.json through internal/config, invariants, cross-field fails).
chart-check: chart-lint
	helm template displays $(CHART) -n displays -f $(CHART_VALUES) | \
		go run github.com/yannh/kubeconform/cmd/kubeconform@v0.6.7 -strict -summary
	go test ./deploy/helm/

image:
	docker buildx build --platform linux/amd64 -t ghcr.io/csubj/displays:dev --load .

# Regenerate the checked-in animations (assets/animations/). The ferry is a
# set: one loop per weather condition and time of day, plus manifest.json.
animations:
	python3 tools/pixelframes/weather_set.py \
		--out assets/animations/seattle-ferry --sheet
	python3 tools/pixelframes/bus_set.py \
		--out assets/animations --sheet
	python3 tools/pixelframes/pixelframes.py --scene seattle-ferry-34 \
		--out assets/animations --gif seattle-ferry-34.gif --no-payload \
		--preview 0 --preview-scale 6
