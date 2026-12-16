## Summary

<!-- Briefly describe what this PR changes and why. -->

## Type of Change

- [ ] Bug fix
- [ ] New feature
- [ ] Refactor / performance improvement
- [ ] Documentation / deployment / CI

## Verification

- [ ] `gofmt -s` / `go vet ./...` / `go test -race -count=1 ./...`
- [ ] `golangci-lint run --build-tags=e2e ./...`
- [ ] Web UI build & tests (`cd web && npm run build && node --test src/__tests__/bugs_prop.test.mjs`)
- [ ] SDK tests (`sdk/ts`, `sdk/python`, `pkg/sdk`) if API schemas changed
- [ ] Live cluster / E2E verification (describe below if applicable)

## Notes for Reviewers

<!-- Screenshots for UI changes, migration numbers, breaking changes, etc. -->
