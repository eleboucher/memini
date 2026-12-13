# Distribution beyond the Forgejo release

The release workflow (`.forgejo/workflows/release.yml`) publishes server artifacts in one place only:

- four archives on the Forgejo release, `memini_<version>_<os>_<arch>.tar.gz` for `linux` and `darwin` on `amd64` and `arm64`, each holding one directory `memini_<version>_<os>_<arch>/` with `memini`, `LICENSE` and `README.md`, plus `memini_<version>_checksums.txt` and its cosign bundle;
- the image at `git.erwanleboucher.dev/<user>/memini` and `registry.erwanleboucher.dev/<user>/memini`, tagged `<version>` and `<major>.<minor>`, signed with cosign.

This page lists what it takes to publish the same artifacts in four more places. None of it is wired up: the files below exist in the repository but nothing reads them, and no workflow publishes to GitHub, GHCR, a Homebrew tap or the MCP registry. Each step needs an account, a token or a decision that belongs to the owner.

| Target                | File in the repository               | Blocked on                                                         |
| --------------------- | ------------------------------------ | ------------------------------------------------------------------ |
| Image without a shell | `Dockerfile`, stage `nonroot`        | a tag name and a step in the release workflow                      |
| GitHub release assets | none (snippet below)                 | a GitHub repository and a token                                    |
| GHCR image            | none (snippet below)                 | a classic personal access token with `write:packages`              |
| Homebrew tap          | `packaging/homebrew/memini.rb`       | a tap repository, and checksums from a real release                |
| MCP registry          | `packaging/mcp-registry/server.json` | a GitHub login; the GHCR image and a label for the container entry |

Most deployments run the image on Kubernetes from the Helm chart, behind HTTPS, with the plugins on each laptop pointing at it through `MEMINI_BASE_URL` and `MEMINI_API_KEY`. For that case the image targets matter most: a GHCR copy the chart can pull without access to the personal registries, and optionally the tag without a shell. The Homebrew formula puts the `memini` binary on a laptop, which is what the CLI's remote commands need and also the single-binary install. The MCP registry entry leads with a remote entry whose host and API key the user fills in, and keeps a local container as the second option.

## The image without a shell

The released image is built on `gcr.io/distroless/static-debian13:debug-nonroot`, which carries a busybox shell. The `Dockerfile` now also has a `nonroot` stage: the same binary, user, environment, port and entrypoint on `gcr.io/distroless/static-debian13:nonroot`, which has no shell. It is not the default target: a build without `--target` still produces the debug image, so the existing workflows are unchanged.

```sh
docker build --target nonroot -t memini:nonroot .
```

Once a tag like `<version>-nonroot` is published (snippet below), a Helm release switches to it by overriding the image tag, and the digest, because the released chart pins the default image's digest and a digest takes precedence over the tag:

```yaml
controllers:
  main:
    containers:
      main:
        image:
          tag: "<version>-nonroot"
          digest: ""
```

Built locally, it served `/readyz`, stored a memory over REST and answered an MCP `initialize` over stdio (`memini mcp`); `docker run --entrypoint sh` failed with `executable file not found`. What it loses is only the shell: `docker exec … sh` and `kubectl exec … sh` stop working. Nothing in `compose.yaml`, `compose.sqlite.yaml` or the Helm chart runs a shell inside the memini container (the chart's `fsck` CronJob uses its own `curlimages/curl` image).

To publish it, add a second metadata and build step to the `container` job in `release.yml`, after `Build and push`. The tag suffix is a choice; `-nonroot` is shown:

```yaml
- name: Compute image metadata (nonroot)
  id: meta-nonroot
  uses: https://data.forgejo.org/docker/metadata-action@v6
  with:
    images: |
      git.erwanleboucher.dev/${{ vars.USERNAME }}/memini
      registry.erwanleboucher.dev/${{ vars.USERNAME }}/memini
    flavor: |
      latest=false
      suffix=-nonroot
    tags: |
      type=semver,pattern={{version}}
      type=semver,pattern={{major}}.{{minor}}
- name: Build and push (nonroot)
  id: build-nonroot
  uses: https://data.forgejo.org/docker/build-push-action@v7
  with:
    context: .
    target: nonroot
    platforms: linux/amd64,linux/arm64
    push: true
    tags: ${{ steps.meta-nonroot.outputs.tags }}
    labels: ${{ steps.meta-nonroot.outputs.labels }}
    build-args: |
      VERSION=${{ github.ref_name }}
      REVISION=${{ github.sha }}
      DATE=${{ steps.build-meta.outputs.created }}
    cache-from: type=registry,ref=registry.erwanleboucher.dev/${{ vars.USERNAME }}/memini-buildcache:release
```

and sign `${{ steps.build-nonroot.outputs.digest }}` in the `Cosign sign image` step the same way as the main digest. Keep the two final stages of the `Dockerfile` in step when either changes.

## GitHub release assets

GitHub can hold a copy of each release's archives so that people who do not reach the Forgejo instance can download them. Prerequisites:

1. A GitHub repository for the mirror. If it should also carry the source, Forgejo can push to it: repository **Settings → Repository → Mirror Settings → Add Push Mirror**, with a GitHub fine-grained token that has **Contents** (and **Workflows**, if `.github/workflows` is pushed) on that repository. Forgejo's documentation warns that a push mirror force-pushes and overwrites the remote.
2. A token that can create releases there: a fine-grained token with **Contents: read and write** on that repository. Store it as a Forgejo secret, for example `GH_RELEASE_TOKEN`, and the repository as a variable, for example `GH_MIRROR_REPOSITORY` (`owner/repo`).

Then add this step to the `container` job in `release.yml`, after `Upload assets to release`, where the archives already exist in the workspace. It follows the style of the Forgejo upload above it and needs only `curl` and `jq`:

```yaml
- name: Mirror release assets to GitHub
  env:
    GH_TOKEN: ${{ secrets.GH_RELEASE_TOKEN }}
    GH_REPO: ${{ vars.GH_MIRROR_REPOSITORY }}
    TAG: ${{ needs.release.outputs.tag }}
  run: |
    set -euo pipefail
    if [ -z "${GH_TOKEN:-}" ]; then
      echo "GH_RELEASE_TOKEN secret is empty or missing" >&2
      exit 1
    fi
    VERSION="${TAG#v}"
    # target_commitish only matters when the tag is not on GitHub yet; it
    # must name a commit GitHub has (a push mirror provides it).
    RELEASE_ID="$(jq -n --arg tag "$TAG" --arg sha "$GITHUB_SHA" \
      '{tag_name: $tag, name: $tag, target_commitish: $sha, draft: false, prerelease: false}' \
      | curl -fsS -X POST \
          -H "Authorization: Bearer ${GH_TOKEN}" \
          -H "Accept: application/vnd.github+json" \
          --data-binary @- \
          "https://api.github.com/repos/${GH_REPO}/releases" \
      | jq -r '.id')"
    for FILE in memini_"${VERSION}"_*.tar.gz "memini_${VERSION}_checksums.txt" "memini_${VERSION}_checksums.txt.cosign.bundle"; do
      curl -fsS -X POST \
        -H "Authorization: Bearer ${GH_TOKEN}" \
        -H "Content-Type: application/octet-stream" \
        --data-binary "@${FILE}" \
        "https://uploads.github.com/repos/${GH_REPO}/releases/${RELEASE_ID}/assets?name=${FILE}" > /dev/null
    done
```

The release notes stay on Forgejo; pass `--arg body` the way the `release` job does if GitHub should carry them too.

## GHCR image

GitHub Packages accepts only a classic personal access token; to push it needs the `write:packages` scope. Store it as a Forgejo secret, for example `GHCR_TOKEN`, with the GitHub user as a variable, for example `GHCR_USERNAME`.

The cheapest mirror is a third destination on the existing build, so GHCR receives the same digest as the two personal registries and the archives are still extracted from that one build. In the `container` job of `release.yml`:

```yaml
- name: Login to ghcr.io
  uses: https://data.forgejo.org/docker/login-action@v4
  with:
    registry: ghcr.io
    username: ${{ vars.GHCR_USERNAME }}
    password: ${{ secrets.GHCR_TOKEN }}
```

then add `ghcr.io/${{ vars.GHCR_USERNAME }}/memini` to the `images:` list of the `Compute image metadata` step, and the same reference with `@${DIGEST}` to the `cosign sign` command (cosign reads the Docker login the step above writes, as it already does for the two personal registries). A package published for the first time is private on GHCR; make it public in the package's settings once, which GitHub does not let you undo.

A Helm release then pulls from GHCR by setting `controllers.main.containers.main.image.repository` to `ghcr.io/<user>/memini`. Because GHCR receives the same digest, the digest the released chart pins still matches and can stay.

## Homebrew tap

`packaging/homebrew/memini.rb` is a formula for the four release archives. Homebrew changes into the archive's single top-level directory before `install` runs, so `bin.install "memini"` finds the binary. It loads with Homebrew and resolves the right URL on macOS and Linux for both architectures, and `brew style` reports no offenses, but it has never installed anything: its version is the last tag in this repository (`0.7.41`) and its four checksums are zeros, which brew refuses.

To use it:

1. Create a tap repository. On GitHub, naming it `homebrew-<name>` lets users run `brew tap <user>/<name>`; anywhere else, users run `brew tap <user>/<name> <git-url>`.
2. Copy the formula to `Formula/memini.rb` in the tap.
3. For each release, set `version` and replace each `sha256` with the matching line from `memini_<version>_checksums.txt`.
4. Users then run `brew install <user>/<name>/memini`; `brew test memini` checks that `memini version` prints the version.

On a laptop that talks to a remote server, the binary is for the commands that take its URL, for example `memini import --remote "$MEMINI_BASE_URL"` (the token defaults to `MEMINI_API_KEY`) and `memini connect <host> --url "$MEMINI_BASE_URL/mcp" --api-key …`. Run without those flags, the same binary is a complete local install: `memini` serves HTTP and `memini mcp` serves stdio on a local SQLite store.

Step 3 can be automated later as one more job in `release.yml` that edits the formula from the checksums file and pushes to the tap with its own token. That job is not written here because it would push to a repository that does not exist yet.

## MCP registry

`packaging/mcp-registry/server.json` describes memini for the official MCP registry and validates against the registry's current published schema (`2025-12-11`). It has two entries.

**`remotes`: your own server (the main case).** A `streamable-http` entry whose URL is `https://{host}/mcp`, with `host` a variable the user fills in, an `Authorization: Bearer {api_key}` header marked secret, and an optional `X-Memini-Home` header. A client that installs it asks for the host name of the user's server and their API key, the same two values the plugins take as `MEMINI_BASE_URL` and `MEMINI_API_KEY`. It needs no image. The registry's URL validator has a case for a host that is entirely a template variable and rejects loopback, private and `.local`-style hosts once filled in; whether a given MCP client prompts for remote variables is up to that client. Neither has been tried against the live registry or a client.

**`packages`: a local container.** An `oci` entry that runs the image as a stdio server (`docker run … <image> mcp`) with a named volume `memini-data` mounted at `/home/nonroot`, where the image keeps its SQLite database, and offers `MEMINI_NAMESPACE`, `MEMINI_HOME` and the embedding settings as environment variables. Things to know about it:

- It is a separate, local memory store, not the user's shared server.
- Every client that installs it this way starts its own container. Two running at once open the same SQLite file from two processes.
- Without `MEMINI_NAMESPACE`, the namespace comes from the container's working directory (`nonroot`), not from the user's project.
- The registry accepts OCI images only from public registries (Docker Hub, `ghcr.io`, Quay, Google Artifact Registry, Azure Container Registry, `mcr.microsoft.com`). The two personal registries do not qualify, so the entry names `ghcr.io/eleboucher/memini`, which exists only once the GHCR mirror above is running. That name is a proposal, not one the repository publishes today.
- The registry checks ownership of an image through the label `io.modelcontextprotocol.server.name`, whose value must equal `name` in `server.json`. The released image carries no such label. Adding it to the `labels:` input of the `Compute image metadata` step in `release.yml` puts it on every registry's copy (it changes the image's config, so the digest changes, but not what runs).

Until the GHCR image exists with that label, publish without the `packages` array; the registry accepts a version with `remotes` alone.

`name` is `io.github.eleboucher/memini`. Publishing under `io.github.<user>/` requires logging in as that GitHub user; a name under the personal domain (for example `dev.erwanleboucher/memini`) requires DNS or HTTP verification of that domain instead.

To publish:

1. Set `version` (and, if `packages` stays, the tag in its `identifier`) to the release.
2. Install `mcp-publisher` from the registry's releases, then run `mcp-publisher login github` (or `--token` with a GitHub token in CI) and `mcp-publisher publish packaging/mcp-registry/server.json`.
