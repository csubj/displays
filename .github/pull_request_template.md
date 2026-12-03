## What this changes

<!-- One or two sentences. If it changes the API, the chart values or a device
     driver, say so explicitly — callers and the cluster depend on those. -->

## Checks

- [ ] `make lint` passes (gofmt, vet, staticcheck, govulncheck, actionlint)
- [ ] `go test ./...` passes
- [ ] `make chart-check` passes when the chart or config schema changed
- [ ] `hadolint Dockerfile` and `ruff check tools` pass when those changed
- [ ] README or `docs/` updated when behaviour, values or endpoints changed

## Release notes

- [ ] `deploy/helm/displays/Chart.yaml` `version` and `appVersion` bumped if this
      lands as a release (a `vX.Y.Z` tag must match both)
