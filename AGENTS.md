# Notes for working on udone

## Docs about unreleased features

The docs can be published before the feature they describe is released. Give
such a passage the version it will come in:

```tsx
<p data-since="0.3.0">…</p>
```

A whole new page takes `since: "0.3.0"` in `web/src/docs/pages.tsx` instead. Both
show once that version is released (see `web/src/docs/release.ts`). If the release
gets another number, change them.

## Changelog and releases

A change that users of udone notice gets a line or two in `CHANGELOG.md`, under
`[Unreleased]`.

To release, rename that heading to the version and date, such as
`## [v0.4.0] - 2026-12-11`, add an empty `[Unreleased]` above it, merge, and
push the `v0.4.0` tag. Without the section the release fails.

The first release of a minor version, such as v0.9.0, also adds an app that it
wrote to `cmd/udone/testdata/released`; a test fails until it is there and says
how to make it. Never change the apps of older releases: they are what people
have.

Open the section, before its first `###`, with a few sentences for the release
page on GitHub: what users gain, the main thing first, and what upgrading needs.
The page shows that and links to the rest. A section with no opening, as of a
small fix, is shown whole.

The Release notes page of the docs (`web/src/docs/ReleaseNotes.tsx`) is not
that list: it says, for people choosing whether to upgrade, what to do when
upgrading and the handful of things the release brings, each in a sentence or
two, linking to the docs. Write the release's entry at the top of `notes` in the
pull request that releases it; the page shows it once the release is out.

## Publishing the sites

Merging to `main` does not publish udone.dev, docs.udone.dev, or play.udone.dev. Pushing a
`site-` tag, named by the date, on a commit of `main` does:

```sh
git tag -m "Publish the sites" site-2026-12-10
git push origin site-2026-12-10
```

A second one on the same day is `site-2026-12-10.2`. Releases of udone itself
have `v*` tags and publish no site.

After a release of a new minor version, first merge Dependabot's pull request
that moves the Dockerfiles in `web/src/docs/docker` and `examples/go-server` to
its image: the sites are not published while they name another. It comes within
a day; "Check for updates" under Insights > Dependency graph > Dependabot asks
for it at once.

The installers (`install/`) are served from udone.dev, so a fix to them needs
publishing too.
