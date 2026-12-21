# Product profiles

Ship the same Coddy binary with a product name, artwork, defaults and [extensions](extensions.md). The [Studio example](https://github.com/coddy-project/coddy-extentions/blob/0b302e6fee1d79da31512de62b0ef78342d09281/api-v4/studio/product.json) uses the [Workbench extension](https://github.com/coddy-project/coddy-extentions/blob/0b302e6fee1d79da31512de62b0ef78342d09281/api-v4/workbench/main.js). The profile changes the web interface and desktop window. The executable, operating system icon and command name stay the same.

![Studio with project navigation and the Plan mode](../assets/product-profiles/studio-home-dark-1280.png)

## Build a distribution

Put `product.json` next to the executable. Place images under `assets/` and each ZIP at `extensions/<id>.zip` relative to the profile. For Studio, zip `manifest.json` and `main.js` at the root of `extensions/workbench.zip`. Each PNG or SVG can be up to 128 KiB.

```json
{
  "id": "studio",
  "name": "Studio",
  "branding": {
    "logo": "assets/mark.svg",
    "icon": "assets/mark.svg",
    "window_title": "Studio",
    "default_theme": "nord"
  },
  "defaults": { "mode": "plan", "language": "ru" },
  "extensions": ["workbench"],
  "versions": { "workbench": ">=1.0.0 <2.0.0" },
  "portable": { "workbench": { "compact": [], "density": ["normal", "compact"] } }
}
```

The browser uses the defaults until a person makes a choice. Modes are `agent`, `plan` and `ask`. Languages are `en` and `ru`. Use a built-in theme, `ext:owner/theme` or a unique theme name in the bundle. `CODDY_UI_THEME` overrides the built-in default.

## Install and run

Review the release and its permissions first. Installing an absolute path explicitly approves the listed packages and enables them. Coddy never discovers a profile in a checkout. Choose either surface after installation.

```sh
coddy product install /opt/studio/product.json
coddy product run studio serve
coddy product run studio desktop
```

A product has a separate home under `CODDY_HOME/products/<id>/state`. Configure its provider on first launch. The operator can pin the expected archive digests in `sha256`, a map from ID to lowercase SHA-256. Coddy records the installed digests even without pins and verifies them on launch. A digest checks bytes. Verify the publisher separately.

## Update and roll back

Stop the product and run `product install` again with the new profile. Each install replaces the product's extension set. Include every package the new release needs. Specify `coddy` for the host version range, `versions` for package ranges and `dependencies` for dependencies between packages. For example, `{"dependencies":{"editor":{"core":">=1.2.0 <2.0.0"}}}` loads `core` before `editor`. Missing dependencies, cycles, digest errors and version conflicts leave the active release unchanged.

To rename a setting on upgrade, add `"migrations":[{"extension":"workbench","from":"<2.0.0","rename":{"dense":"compact"}}]`. The range selects the installed extension version. A rename refuses to overwrite a value. Coddy stages the new configuration and packages before atomically switching the active release. `coddy product rollback studio` restores the previous packages and their configuration snapshot, including provider settings. Session history stays in the shared product home. Protect previous release directories like the current configuration.

## Transfer preferences

While the product is stopped, run `coddy product export studio > prefs.json` and `coddy product import studio prefs.json`. Only `extension_values` entries declared in `portable` travel. An empty list allows booleans. A nonempty list allows exactly those public strings. Never list secrets. Provider credentials, free text, hooks and execution permissions stay out of the export. An import for another product or with an undeclared field fails before writing.
