# fontfind CLI

## Install and get help

```sh
go install github.com/npillmayer/fontfind/cmd/fontfind@latest
fontfind --help
fontfind collect --help
fontfind catalog --help
```

From a checkout, use `go build -o ./bin/fontfind ./cmd/fontfind`.

| Command | Use |
| --- | --- |
| `find` | Select a catalog resource and report actual metadata and confidence. |
| `obtain` | Select and load validated static bytes; optionally cache them. |
| `export` | Obtain and write a new local file. |
| `catalog refresh` | Explicitly generate/fetch and save catalog metadata. |
| `catalog import` | Validate and publish an existing saved catalog. |
| `catalog inspect` | Report saved metadata and record problems without opening fonts. |
| `inspect` | Read one font file and report faces and axes. |
| `prepare` | Extract or instance one explicit font into static bytes. |
| `collect` | Read requirements, gather project fonts and publish `fonts.yaml`. |

## Save or import a catalog

Choose the provider available on your computer:

```sh
fontfind catalog refresh --provider fontconfig --output catalogs/fontconfig.txt
fontfind catalog refresh --provider macos --output catalogs/macos.json
fontfind catalog refresh --provider windows --output catalogs/windows.json --timeout 5m
```

Google refresh uses `GOOGLE_FONTS_API_KEY` and fetches metadata only:

```sh
fontfind catalog refresh --provider google --output catalogs/google.json
fontfind catalog inspect --provider google --input catalogs/google.json --json
fontfind catalog import --provider macos --input saved/fonts.json --app-key myapp
```

Use `--app-key` instead of `--output` to save to the configured per-user location.
Provider names are always `fontconfig`, `macos`, `windows` or `google`; saved
readers work on every host. Import preserves resource paths and does not copy fonts.

## Match ordered preferences

```sh
fontfind find --catalog fontconfig:catalogs/fontconfig.txt \
  --family Helvetica --family Arial --weight 400 --weight semi --slant upright --json
```

Repeat `--catalog FORMAT:FILE` in source order. Without explicit catalogs, installed
catalogs are read under `--app-key` (default `fontfind`). Repeat family, weight and
slant flags in priority order; comma-separated lists are not supported.

Use `--descriptor request.json` instead of those preference flags to read:

```json
{"name":["Helvetica","Arial","sans-serif"],"weight":[400,"semi"],"slant":["upright","italic"]}
```

Single-font descriptor files use JSON. Values are arrays, even for one choice;
omitted criteria are unrestricted. Use `{"family":"serif"}` within `name` to
request a literal family called serif. `--generics generics.json` supplies known
memberships, for example `{"Helvetica Neue":["sans-serif"]}`. It does not configure
fallback-family ordering. See [matching usage](../../matching/README.md).

`find` does not refresh, download or prepare output. Add `--prepare` to inspect
relevant catalog files and include preparable collection/variable candidates:

```sh
fontfind find --prepare --catalog macos:catalogs/macos.json \
  --family Example --weight 700 --axis wdth=100 --json
```

## Obtain, export and cache

```sh
fontfind obtain --catalog fontconfig:catalogs/fontconfig.txt --descriptor request.json --json
mkdir -p project/fonts
fontfind export --catalog fontconfig:catalogs/fontconfig.txt --descriptor request.json \
  --output project/fonts/body.ttf --json
fontfind obtain --catalog google:catalogs/google.json --family Roboto \
  --weight 400 --slant upright --cache-app-key myapp --download --json
```

`obtain` retains bytes in memory and reports their size. `export` additionally
writes a new file; the parent must exist and existing files are not overwritten.
Use `--cache`, `--cache-app-key NAME` or `--cache-dir DIRECTORY` for managed local
caching. The cache app key defaults to `fontfind`, independently of the catalog
app key. Directory and explicit cache app key are exclusive.

Google selections always use the managed cache. Only a miss needs `--download`;
hits work offline without an API key. JSON reports `obtained.cached_path` and
`obtained.cache_hit` when caching is used. Cache corruption remains an error.

For catalog-selected variable fonts, add `--prepare` and
`--fonttools-python /path/to/python` to `obtain` or `export`. Static collection
extraction requires `--prepare` but no interpreter. Matching confidence describes
the selection; later obtaining/preparation failures still fail the command.

## Inspect and prepare an explicit file

```sh
fontfind inspect --input assets/Family.ttc --json
fontfind prepare --input assets/Family.ttc --face 0 --output project/fonts/face.ttf
fontfind prepare --input assets/Variable.ttf --axis wght=700 --axis wdth=100 \
  --fonttools-python /path/to/python --cache-app-key myapp \
  --output project/fonts/instance.ttf --json
```

Supply `--face` for collections, including index zero. Omitted axes are pinned to
font defaults; unknown or out-of-range values are errors. Variable instancing
requires an already installed FontTools 4.51.0+ interpreter. CFF2, VARC and variable
color/bitmap candidates remain unsupported. `prepare` can return an in-memory
result without `--output`, or persist it using cache options.

## Collect a project

```sh
fontfind collect --requirements font-requirements.yaml --output prepared-project \
  --catalog fontconfig:catalogs/fontconfig.txt --json
```

Use the explicit YAML source objects shown in the [collection guide](../../collection/README.md).
Unlike single-font descriptors, these requirements use YAML. Face and axes belong
to each source in that file. `--prepare`, `--fonttools-python`, cache options and
`--download` grant the corresponding operations for the entire collection.

Repeat runs verify and reuse existing fonts. `--prune` removes obsolete owned
files after successful publication; use it only when no older mapping is in use.
The generated `fonts.yaml` is separate from stdout's report. JSON/text report the
publication state and original, selected and prepared resource details.

## Handle reports and exit codes

Use `--json` for machine-readable reports. Unknown actual metadata appears as
`null`; unavailable local paths are omitted. Inspect confidence as well as status:
success can have `HIGH`, `MODERATE` or `LOW` confidence.

| Exit code | Meaning |
| --- | --- |
| 0 | Completed successfully; an empty valid catalog also succeeds. |
| 1 | No match from `find`, `obtain`, `export` or a collection requirement. |
| 2 | Invalid input, unsupported candidate, IO, download, preparation or publication failure. |

A collection no-match joined with an operational failure exits 2. A late cleanup
failure can also exit 2 after a mapping became usable; inspect its reported
publication state. Catalog inspection record diagnostics do not themselves make
the command fail.

`obtain`, `export`, `inspect`, `prepare`, `collect`, `catalog refresh`,
`catalog import` and `catalog inspect` accept `--timeout` (default two minutes).
For `collect`, it covers the whole operation. `find` has no `--timeout` flag,
including with `--prepare`. Ctrl-C requests cancellation. A completed publication
is not rolled back by a later cancellation or cleanup failure.
