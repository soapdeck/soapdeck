# Contributing to SoapDeck

Thanks for helping. Bug reports, fixes, documentation and examples from real SOAP services are all useful.

## Reporting bugs

Open an issue with the SoapDeck version (`soapdeck version`), your operating system, what you did, what you expected and what happened. If a service is involved, attach the smallest WSDL or request that shows the problem.

**Remove secrets and customer data first.** WSDLs, SoapUI projects and SOAP messages often contain passwords, tokens, internal host names and personal data. Replace them with placeholders before attaching anything. For security problems, follow [SECURITY.md](SECURITY.md) instead of opening an issue.

## Building

You need only Go (the version in `go.mod`). There is no C toolchain, Node.js or Java involved.

```sh
go build -o soapdeck ./cmd/soapdeck      # soapdeck.exe on Windows
./soapdeck                               # opens the app
```

The web UI is plain JavaScript and CSS in `internal/server/web/`, embedded into the binary at build time. Rebuild and restart after changing it.

## Before you open a pull request

```sh
gofmt -l .          # must print nothing
go vet ./...
go test ./...
```

CI runs the same checks on Linux, Windows and macOS. Please also:

- keep each pull request to one change, with tests for new behaviour;
- update the docs in `docs/` and the README when you change what users see. `docs/scripting.md` is checked by a test: examples marked `<!-- check: … -->` must pass;
- write user-facing text in plain, sentence-case English;
- avoid new dependencies where a few lines of code will do. If one is needed, explain why and check that its license is compatible with Apache-2.0.

`internal/query/engine.bundle.js` is a build of fontoxpath and slimdom made with `scripts/query-bundle.cjs`. Change it only when updating those libraries.

## Project layout

| Path | What it holds |
|---|---|
| `cmd/soapdeck` | The command line: app, `test`, `load`, `mock`, `mcp` |
| `internal/wsdl` | WSDL 1.1/2.0 and XSD parsing, sample request generation |
| `internal/soapclient` | Sending requests: TLS, auth, WS-Security, MTOM |
| `internal/suite` | Test suites, assertions and JavaScript scripting |
| `internal/mock` | Mock services |
| `internal/server` | Local HTTP API and the embedded web UI |
| `internal/projfile`, `internal/soapui` | Project folders for git, SoapUI import |
| `docs` | User guide and scripting guide |
| `testdata` | Sample WSDLs, a sample SoapUI project and test-only keys |

## License

By contributing, you agree that your contribution is licensed under the [Apache License 2.0](LICENSE), the same license as the project.
