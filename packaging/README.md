# Package manifests

Reviewed copies of what `goreleaser release` writes to `dist/` for each release. They are not used
by the release: the `packages` job of `.github/workflows/release.yml` publishes the files from
`dist/` (with the real version and SHA-256 values) once the GitHub release is published:

- `xver-cloud/homebrew-tap` — `homebrew/Formula/xverctl.rb` (a formula, not a cask), pushed by
  `scripts/push-package.sh`
- `xver-cloud/scoop-bucket` — `scoop/xverctl.json`, pushed by `scripts/push-package.sh`
- `microsoft/winget-pkgs` — the three files of `winget/`, under
  `manifests/x/XVerCloud/xverctl/<version>/`, as a pull request from `xver-cloud/winget-pkgs` opened
  by `scripts/winget-pr.sh`

`@VERSION@`, `@DATE@` and `@SHA256_<OS>_<ARCH>@` mark the values each release fills in. The Windows
binaries are not signed; winget accepts unsigned portable zips, SmartScreen may warn on first run.
