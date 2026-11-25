# Package manifests

Reviewed copies of what `goreleaser release` writes to `dist/` for each release. They are not
published automatically: after a release, take the files from `dist/` (they have the real version
and SHA-256 values) and open a pull request on

- `xver-cloud/homebrew-tap` — `homebrew/Formula/xverctl.rb` (a formula, not a cask)
- `xver-cloud/scoop-bucket` — `scoop/xverctl.json`
- `microsoft/winget-pkgs` — the three files of `winget/`, under
  `manifests/x/XVerCloud/xverctl/<version>/`

`@VERSION@`, `@DATE@` and `@SHA256_<OS>_<ARCH>@` mark the values each release fills in. The Windows
binaries are not signed; winget accepts unsigned portable zips, SmartScreen may warn on first run.
