# memini for opencode v2

Automatic cross-session memory for opencode 2.x: recall before each turn,
capture after, plus a `memini_status` tool.

This is the 2.x entrypoint. For opencode 1.x use
[`@eleboucher/opencode-memini`](https://www.npmjs.com/package/@eleboucher/opencode-memini)
instead — v2 replaced the `{ id, server }` plugin contract with
`{ id, setup }`, so the two are not interchangeable.

## Install

```jsonc
{
  "plugins": ["@eleboucher/opencode-memini-v2@latest"],
}
```

Or pin a version:

```jsonc
{
  "plugins": ["@eleboucher/opencode-memini-v2@0.7.19"],
}
```

`opencode plugin add @eleboucher/opencode-memini-v2@latest` writes the entry
for you. opencode follows `name@latest` and version ranges on its own; a bare
package name stays on the version it first installed until you run
`opencode plugin update`.

## Configure

Use the object form to pass options:

```jsonc
{
  "plugins": [
    {
      "package": "@eleboucher/opencode-memini-v2@latest",
      "options": { "namespace": "my-project" },
    },
  ],
}
```

Options and environment variables are documented in the
[integration README](https://git.erwanleboucher.dev/eleboucher/memini/src/branch/main/integrations/opencode/README.md).

## From a checkout

A path entry must name the plugin directory; opencode skips a path to a single
file. It does not install dependencies for path-loaded plugins — this one has
none, so it just works:

```jsonc
{
  "plugins": ["/absolute/path/to/memini/integrations/opencode/plugin"],
}
```

## Requirements

A running [memini](https://git.erwanleboucher.dev/eleboucher/memini) server;
point the plugin at it with `MEMINI_BASE_URL`.

This package has no runtime dependencies. It does not import
`@opencode/plugin`: `Plugin.define` is an identity function upstream, so the
module's default export is the same plain `{ id, setup }` object either way,
and skipping the dependency means there is no SDK version to keep matched
against your opencode build.
