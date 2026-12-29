# Go dependency updates

Dependabot maintains the Go module files under `tui/`. Nix also needs the
fixed-output `vendorHash` in `nix/dotfiles-manager.nix`; changing `go.mod` or
`go.sum` alone can otherwise cause a package build to fail.

The `update-go-vendor-hash` workflow checks open Dependabot Go module PRs at
minute 37 each hour (UTC; GitHub may start a scheduled workflow later). It can
also be run manually from `main`. Nothing is updated if there is no eligible
PR or the hash is already correct.

1. Only changes to `tui/go.mod` and/or `tui/go.sum` on same-repository
   Dependabot Go branches targeting `main` are eligible.
2. A read-only job builds the exact PR head with an intentionally invalid
   hash using Nix's locked inputs. It checks the resulting hash against the
   exact Go modules derivation and builds the package with tests enabled.
3. A separate write job checks the PR again and commits only the verified
   `vendorHash` to the exact original branch head. A changed head causes the
   commit to be refused; an already updated PR is not processed again.

No dependency code runs with write permissions. The workflow never merges
PRs, changes the Nix input lockfile, or activates a system. It also never
writes a hash if dependency resolution or the package build fails.

After the bot's commit, GitHub may require a maintainer to select **Approve
workflows to run** on the PR before the ordinary native `check` workflow runs
again. Review the dependency update and wait for every native check before
merging as usual. This preserves the default GitHub token restrictions rather
than using a long-lived token to bypass approval.

Run the isolated workflow regression tests locally with:

```sh
python3 -B tests/test-go-vendor-hash.py
```

References: [Nixpkgs Go packaging](https://nixos.org/manual/nixpkgs/unstable/#ssec-language-go),
[GitHub Actions token behavior](https://docs.github.com/en/actions/concepts/security/github_token).
