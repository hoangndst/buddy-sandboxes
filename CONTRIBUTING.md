# Contributing

Thanks for helping with Buddy Sandboxes. This repository is the Kubernetes operator, API, CLI, console, and docs site for isolated agent sandboxes.

Participation is covered by the [Code of Conduct](CODE_OF_CONDUCT.md).

## Ways to contribute

- Report a bug or request a feature with the issue templates.
- Improve docs in `docs/` or the Hugo site under `site/`.
- Fix operator, API, CLI, or console bugs.
- Add tests for the change you propose.

For a larger change, open an issue first so the approach can be discussed.

Do not file security vulnerabilities as public issues. Follow [SECURITY.md](SECURITY.md).

## Development setup

You need Go 1.25 or newer, Docker, kubectl, and a local Kubernetes cluster such as Kind.

```bash
git clone https://github.com/hoangndst/buddy-sandboxes.git
cd buddy-sandboxes
make test
make fmt vet
make lint
```

Console work lives in `ui/`:

```bash
cd ui
bun install
bun run lint
bun run typecheck
bun run test
bun run build
```

The public docs site lives in `site/`. See [README.md](README.md) for operator install and CLI examples, and [ui/README.md](ui/README.md) for console setup.

## Pull requests

1. Branch from `main`.
2. Keep the change focused.
3. Run the checks that match the files you touched.
4. Update docs when behavior or setup changes.
5. Open a pull request against `main` and fill in the template.

By submitting a contribution, you agree that it is licensed under the [Apache License 2.0](LICENSE), including section 5 on inbound contributions. This project does not currently require a DCO sign-off or a CLA.
