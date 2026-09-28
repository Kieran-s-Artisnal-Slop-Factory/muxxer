# 0.4.0 September 28th 2026

## Features

- Updated readerr to v0.5.0
- updated local-sync-template to v0.2.0
- Added [notey](https://github.com/Kieran-s-Artisnal-Slop-Factory/noteyl)
- Added [useful](https://github.com/Kieran-s-Artisnal-Slop-Factory/useful)
- Added [planee](https://github.com/Kieran-s-Artisnal-Slop-Factory/planee)


# 0.3.1 August 30th 2026

## Features

- Updated readerr to v0.3.0
- Updated Workoutt to v0.3.0
- updated local-sync-template to latest version

# 0.3.0 August 22nd 2026

## Features

* **Scheduled backups from the admin panel.** Create recurring backup schedules with configurable frequency and retention. Backups are stored per schedule, can be downloaded from `/admin/backups`, and all backup actions are audited. Static apps are excluded.
* **About modal for apps.** Apps with a `README.md` now show an **About** button with the rendered README, including from the Available to add list.
* **App update checks.** Admins can check configured apps for upstream changes, see how many commits they are behind, and review upstream changelog entries before updating.
* **`muxaddapp` in the gateway.** **Tools → Create app manifest** now provides the same web form as `muxaddapp --web`.

## Other

* **Tests.** Added a reusable web test harness and expanded backup, API, and form coverage.
* **Docs.** Updated admin, developer, and user documentation for backups, the About pipeline, app creation, kinds, and new routes.

# 0.2.0 August 13th 2026

## Features

* **Framework-specific frontend builds.** Added `framework: astro`, `sveltekit`, or `none`, with automatic detection preserved for existing configs.
* **Stronger build validation.** Builds now verify required `index.html`, routes, compression artifacts, and SvelteKit output.
* **New `muxaddapp` command.** Guides users through creating an app manifest and can provide the same flow through a web form.
* **`forge` configuration.** Release notes now support GitHub, GitLab, Gitea, Forgejo, and local repositories.
* **Gateway version and release notes.** The gateway now displays its version and provides its own release-notes modal.
* **Improved release-note modals.** App and gateway release notes now show build dates and commit information.
* **Two new frontend-only apps.** Added `learn-anywhere-builder` and `local-sync-template` as static apps.
* **Updated app versions.** Bumped Workoutt and Readerr to v0.2.0.

## Bug Fixes

* **Static apps no longer offer database downloads.** Download options and endpoints now correctly reject apps without databases.
* **Recursive Docker submodule fallback.** Docker builds now clone nested submodules correctly.
* **Preserved gateway release notes with external configs.** Builds now correctly handle changelogs when the config is outside the repository.
* **No unnecessary Node requirement.** Apps using only the `none` framework no longer require Node/npm.
* **App logs are cleaned up.** Logs are now removed when apps or accounts are deleted.
* **Fixed API asset tests.** Tests now correctly verify that unshipped public assets remain protected.

## Other

* **Documentation overhaul.** Updated architecture, admin, developer, app-source, static-app, and user documentation to match the current implementation.
* **Updated code comments.** Corrected outdated comments across `internal/` and `cmd/`.
* **Updated patches.** Corrected stale claims and context in hardening and generator patches.
* **Repository cleanup.** Removed an obsolete `.work/` directory.
* **Refactor plan.** Added `further-cleanup.md` documenting opportunities for future cleanup.
* **Kinds system documentation.** Added comprehensive documentation covering app kinds and their implementation.
* **Documentation corrections.** Fixed inaccuracies around static apps, app configuration, PWA assets, and troubleshooting.
* **Static kind expansion plan.** Documented the staged plan for supporting multiple frontend frameworks.
* **Submodule documentation.** Added guidance for recursive submodules and repository maintenance.
* **Static app documentation.** Documented the two new static apps and related build configuration.
* **User documentation.** Updated getting-started documentation for static apps.
* **Tests.** Added static-kind coverage and updated documented test counts.

# 0.1.0 July 22nd 2026

* Initial release.
