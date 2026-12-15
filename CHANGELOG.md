# Changelog

## [0.7.2](https://github.com/Himenon/playwright-coverage-reporter/compare/@himenon/playwright-coverage-reporter-v0.7.1...@himenon/playwright-coverage-reporter-v0.7.2) (2026-12-15)


### Bug Fixes

* name the source files the scanner stops on instead of crashing ([8639913](https://github.com/Himenon/playwright-coverage-reporter/commit/86399130bc61362c0c453525a97e3399c1d3f3e2))
* stop the source scan from crashing on multi-line object return types ([dd2a309](https://github.com/Himenon/playwright-coverage-reporter/commit/dd2a3097f050c25f2b7838f0550584e20182f1ad))

## [0.7.1](https://github.com/Himenon/playwright-coverage-reporter/compare/@himenon/playwright-coverage-reporter-v0.7.0...@himenon/playwright-coverage-reporter-v0.7.1) (2026-12-14)


### Bug Fixes

* match V8 functions to source functions by position ([df2d1fe](https://github.com/Himenon/playwright-coverage-reporter/commit/df2d1fefa8dd58861be710894dd2798a0c857366))

## [0.7.0](https://github.com/Himenon/playwright-coverage-reporter/compare/@himenon/playwright-coverage-reporter-v0.6.0...@himenon/playwright-coverage-reporter-v0.7.0) (2026-12-14)


### Features

* split shared-page coverage per test case, add db schema and low-measured warning ([95eb68f](https://github.com/Himenon/playwright-coverage-reporter/commit/95eb68f98dbcbd003b30dfa227f9234ef7214805))

## [0.6.0](https://github.com/Himenon/playwright-coverage-reporter/compare/@himenon/playwright-coverage-reporter-v0.5.0...@himenon/playwright-coverage-reporter-v0.6.0) (2026-12-14)


### Features

* add per-test coverage map (SQLite) and query commands ([e4feb7b](https://github.com/Himenon/playwright-coverage-reporter/commit/e4feb7b79f190618e7e9eed5a738617fbec83060))


### Code Refactoring

* resolve oxlint warnings in per-test recording ([ac441e9](https://github.com/Himenon/playwright-coverage-reporter/commit/ac441e9077101832b786c317d5015632bf650719))

## [0.5.0](https://github.com/Himenon/playwright-coverage-reporter/compare/@himenon/playwright-coverage-reporter-v0.4.0...@himenon/playwright-coverage-reporter-v0.5.0) (2026-12-12)


### Features

* add PWCOV_REGISTER_FORCE_EXIT=1 option to register preload ([a3d5139](https://github.com/Himenon/playwright-coverage-reporter/commit/a3d5139af1126cc4131b6e57279b2a60a9e0849b))

## [0.4.0](https://github.com/Himenon/playwright-coverage-reporter/compare/@himenon/playwright-coverage-reporter-v0.3.0...@himenon/playwright-coverage-reporter-v0.4.0) (2026-12-12)


### Features

* address v0.3.0 feedback (uncalled fn lines, register debug & exclusion, lightweight browser mode, per-worker gzip streams, docs) ([47d8201](https://github.com/Himenon/playwright-coverage-reporter/commit/47d820121f2f683575623ab96bc3dc7b3daa69aa))

## [0.3.0](https://github.com/Himenon/playwright-coverage-reporter/compare/@himenon/playwright-coverage-reporter-v0.2.2...@himenon/playwright-coverage-reporter-v0.3.0) (2026-12-12)


### Features

* fix tsx function/union coverage, add register preload, gzipped CSR streams, multi-server config, and tsx-api-app example ([af9ff9b](https://github.com/Himenon/playwright-coverage-reporter/commit/af9ff9b4035f7feedd57f13946270e9a2065fdb6))
* skip `pwcov finalize` when zero tests were executed (such as `playwright test --list`) so listing tests does not fail in environments without `rootDir` or coverage artifacts ([af9ff9b](https://github.com/Himenon/playwright-coverage-reporter/commit/af9ff9b4035f7feedd57f13946270e9a2065fdb6))

## [0.2.2](https://github.com/Himenon/playwright-coverage-reporter/compare/@himenon/playwright-coverage-reporter-v0.2.1...@himenon/playwright-coverage-reporter-v0.2.2) (2026-12-12)


### Bug Fixes

* resolve HTTP sourcemap relative paths, single-line ternary branch ranges, and late-attach warnings ([1305f4a](https://github.com/Himenon/playwright-coverage-reporter/commit/1305f4a1612f5b9f0d10133ccb42d8c64b16c533))

## [0.2.1](https://github.com/Himenon/playwright-coverage-reporter/compare/@himenon/playwright-coverage-reporter-v0.2.0...@himenon/playwright-coverage-reporter-v0.2.1) (2026-12-12)


### Bug Fixes

* address all v0.2.0 findings (race-free context coverage, V8 function projection, span overlap, default excludes, external maps, diagnostics, shard thresholds) ([e31378d](https://github.com/Himenon/playwright-coverage-reporter/commit/e31378d042ca5dd3d4c88c722ef5dc3ce2c99c2a))

## [0.2.0](https://github.com/Himenon/playwright-coverage-reporter/compare/@himenon/playwright-coverage-reporter-v0.1.0...@himenon/playwright-coverage-reporter-v0.2.0) (2026-12-11)


### Features

* **report-ui:** add keyboard navigation (ArrowUp/Down/Left/Right) to file tree ([04a68bf](https://github.com/Himenon/playwright-coverage-reporter/commit/04a68bfe4ee04970bbf9a1900c2ae7ae30577262))
* **report-ui:** add Storybook v11 preview and enable direct file:// opening via IIFE build ([5503145](https://github.com/Himenon/playwright-coverage-reporter/commit/55031450df8d1b626d658e3c886c4ec148ad72f6))
* **report-ui:** add VS Code-style file tree with coverage scores and Cmd+P quick file search ([d298873](https://github.com/Himenon/playwright-coverage-reporter/commit/d298873aa6f0600cac73fbd5b23372110f7dfebb))


### Bug Fixes

* address v0.1.0 production findings (custom page API, deduped sources, sourcemap & UTF-16 accuracy, CDP lifecycle, source-map-cache) ([96fece5](https://github.com/Himenon/playwright-coverage-reporter/commit/96fece5a059e5ea1f3087779874afccaba105bb3))
* **report-ui:** move DOM focus with roving tabIndex during file tree keyboard navigation ([302ea4d](https://github.com/Himenon/playwright-coverage-reporter/commit/302ea4da1f5c7923be4eb752dafb23fbe7f4f339))


### Code Refactoring

* **report-ui:** remove workspace dropdown and tabs in favor of tree-centric filtering and directory navigation ([92ceb05](https://github.com/Himenon/playwright-coverage-reporter/commit/92ceb052ddc83435b2182638d6bd67bb44623d54))

## 0.1.0 (2026-12-11)


### Features

* add examples/sample-app with pnpm workspace alias, fix exports default condition and brace glob splitting ([4cefa84](https://github.com/Himenon/playwright-coverage-reporter/commit/4cefa847e1e72fee2c066b7e0673bd282c10b873))
* add Next.js 16 example (use cache/client/server, PPR) and Indexed SourceMap support for Turbopack ([bd12858](https://github.com/Himenon/playwright-coverage-reporter/commit/bd1285864d07bfbe3bd4c994cc1905cc3b6363de))
* build static report-ui SPA with hash URL routing and Go embed ([fdbfdcc](https://github.com/Himenon/playwright-coverage-reporter/commit/fdbfdcc60b0e0fd4e24c378d8672a20ccba3a03c))
* configure [@himenon](https://github.com/himenon) npm distribution with 6-platform Go binary optionalDependencies and release workflow ([fcf11fb](https://github.com/Himenon/playwright-coverage-reporter/commit/fcf11fbea948c48eef2d20ff2e3d425d108f03d6))
* implement Go core engine, Playwright TS adapter, reporters, and GitHub Actions CI ([9e4c14b](https://github.com/Himenon/playwright-coverage-reporter/commit/9e4c14babd7ff83345d7d03c08a3a96359dc394b))
* initialize ([a088057](https://github.com/Himenon/playwright-coverage-reporter/commit/a088057db6ca06f4e64b4def44d7bc0fc2599fc3))


### Code Refactoring

* move Go core engine module into packages/pwcov ([975de8a](https://github.com/Himenon/playwright-coverage-reporter/commit/975de8a67a14f6a798674d6d860a5acec064a653))
* rename npm package to @himenon/playwright-coverage-reporter ([c6aa44e](https://github.com/Himenon/playwright-coverage-reporter/commit/c6aa44eac08a8fa4af9ff622e803bf4b18b58971))


### Documentation

* add AGENTS.md with SPEC.md sync and development guidelines ([5698a9b](https://github.com/Himenon/playwright-coverage-reporter/commit/5698a9bcde170af8a09517ebc7de349af653c5d2))
* add architecture and design specification in SPEC.md ([5436f13](https://github.com/Himenon/playwright-coverage-reporter/commit/5436f13ec829353eabbde953a2605831f4a2e0e6))
* add installation and quick start guide to root README.md ([6c43ebc](https://github.com/Himenon/playwright-coverage-reporter/commit/6c43ebcec2b30a139409b9f78403e30108109d0d))
* add Japanese README.md for root, packages, and examples with verification guides ([a4049c4](https://github.com/Himenon/playwright-coverage-reporter/commit/a4049c4f20ac80ccaee71cc4520c171cab5d8e2d))
* keep root README.md user-focused and move development guide to CONTRIBUTING.md ([a8bfd47](https://github.com/Himenon/playwright-coverage-reporter/commit/a8bfd47d6c059678079182b29a6514c6b86a7d6b))
* translate README.md files to English and add Japanese README.ja.md ([afaf574](https://github.com/Himenon/playwright-coverage-reporter/commit/afaf574a144a5e46718d671e66c6797ec0b9f75f))


### Miscellaneous Chores

* set initial release-please version to 0.1.0 ([f260800](https://github.com/Himenon/playwright-coverage-reporter/commit/f2608000736c115683d951cb00527fb0d1758638))
