# Agent work item: landscape Street View frame

Read `../README.md` and `../product.md` first.

## Scope

Own `internal/streetview/streetview.go` and directly related tests in `internal/streetview/` only. Do not edit dashboard files, docs, dependencies, or other Go packages.

## Required result

- Request a landscape Static Street View image (target 640×360) to support the agreed cinematic hero composition. Google permits up to 640×640 pixels; do not exceed provider limits.
- Keep image size in the existing `Client.ImageSize` field so callers/tests can continue to override it.
- Preserve key redaction, request parameters, copyright handling, errors, and transport behavior.
- Update relevant request tests to assert the requested size and keep them provider-contract/unit tests only.

## Checks

- Run `go test ./internal/streetview/...` and `go vet ./internal/streetview/...`.
- Do not use real keys or trigger paid calls; final dimensions/image quality are verified by the integrating agent's short authorized Docker run.

## Delivery note

Report exact changed files and test commands/results. Do not modify unrelated code.
