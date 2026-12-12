# Tickify OS command guide

Run the following commands from the Tickify OS checkout. Install Git, Go from `go.mod`, and Node.js 24 or later with npm. To set up local development, copy `.env.example` to `.env`, set `ADMIN_PASSWORD` privately, and run `npm --prefix web ci`. The [operations guide](OPERATIONS.md) documents application settings and local recovery. To enable the same Git checks for direct Git commands, run `./scripts/admin/install-hooks.sh`.

| Command                                                                                        | Effect                                                                                                                                  |
| ---------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| `./scripts/run.sh [<runner-arg>...]`                                                           | Start Tickify OS in the local development environment.                                                                                  |
| `./scripts/run.sh admin reset`                                                                 | Restore local administrator access using the configured recovery password.                                                              |
| `./scripts/test.sh`                                                                            | Check Go formatting, run vet and race tests, test and build the web UI, compare the embedded dashboard assets, and build the Go binary. |
| `node scripts/commit.mjs --type <type> --message <description> [--scope <scope>] [--breaking]` | Verify and commit the staged snapshot.                                                                                                  |
| `node scripts/commit.mjs 'fix: preserve settings'`                                             | Verify and commit using the supplied Conventional Commits subject.                                                                      |
| `node scripts/commit.mjs --release [--remote <name>]`                                          | Verify and commit the staged release snapshot.                                                                                          |
| `./scripts/push.sh [--dry-run] <remote>...`                                                    | Verify the current branch tip and preflight each named Git remote before publishing the branch.                                         |

## Development

The local runner uses `.env` and stores its default database and build state under `.local/`. Stop it with Ctrl+C in the terminal where it is running. Its local database persists between runs.

Pass runner flags directly to the script. For example, `./scripts/run.sh --env-file "my local.env" --no-vite` reads the environment file relative to the directory from which you invoke the script and skips Vite. `./scripts/run.sh --build-web` rebuilds the embedded dashboard before starting. `./scripts/run.sh --help` lists the runner options.

Stop the local server before running `./scripts/run.sh admin reset`. Set `ADMIN_PASSWORD` to a strong recovery password in the local runtime configuration. A reset clears two-factor authentication, revokes browser sessions and device authorizations, and removes pending pairings.

## Test and commit

Git hooks delegate to scripts in this checkout. The commit-message and staged-file checkers are maintained as shared source files and copied into `scripts/shared/`.

`./scripts/test.sh` verifies the working files. It uses temporary build output and compares the built dashboard with `internal/server/web/dist/`. To refresh those assets, run `npm --prefix web run build` and stage the resulting changes with the web inputs.

`node scripts/commit.mjs` checks staged paths and scans staged files for common credential formats. It validates and builds the snapshot that will be committed. Use `--scope` to supply a Conventional Commits scope. The default subject has no scope.

For a release, stage the intended `VERSION` and any other release changes before invoking `node scripts/commit.mjs --release`. The command checks the version and generates the matching `CHANGELOG.md` entry. It uses a `release: <version>` subject. `--remote <name>` checks that the staged version advances the release tags on the configured Git remote.

## Push remotes

Any explicitly named, configured Git remote is accepted. Dry-run checks the branch update while leaving local and remote refs unchanged. Dry-run uses the verification checks. Live pushes also run any configured pre-push hook. Each remote has its own reported result, so a live multi-remote push can partially succeed. The GitHub workflow handles release tags and draft releases after its checks pass on the default branch.
