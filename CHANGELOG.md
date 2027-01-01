# Changelog

## [0.7.1](https://github.com/dowhaus/kiosksync/compare/v0.7.0...v0.7.1) (2027-01-01)


### Bug Fixes

* **syncer:** bring detached Kiosk Satellite Activity to front for RTSP check ([#31](https://github.com/dowhaus/kiosksync/issues/31)) ([9166a04](https://github.com/dowhaus/kiosksync/commit/9166a04f93812c90b171d41295ad995b264a8387))

## [0.7.0](https://github.com/dowhaus/kiosksync/compare/v0.6.2...v0.7.0) (2026-12-27)


### Features

* add info and restart subcommands ([#29](https://github.com/dowhaus/kiosksync/issues/29)) ([e23425b](https://github.com/dowhaus/kiosksync/commit/e23425ba0d388ebdc43c54690568df68ff84f99e))

## [0.6.2](https://github.com/dowhaus/kiosksync/compare/v0.6.1...v0.6.2) (2026-12-27)


### Bug Fixes

* **kiosk:** read live settings via /api/config/export so secret keys stay idempotent ([#27](https://github.com/dowhaus/kiosksync/issues/27)) ([2206ea4](https://github.com/dowhaus/kiosksync/commit/2206ea42af7c0283b167512976ad23fcbb7998e1))

## [0.6.1](https://github.com/dowhaus/kiosksync/compare/v0.6.0...v0.6.1) (2026-12-27)


### Bug Fixes

* **syncer:** idempotently restart stopped RTSP/ONVIF listener ([#25](https://github.com/dowhaus/kiosksync/issues/25)) ([bce05db](https://github.com/dowhaus/kiosksync/commit/bce05db0a09ed3efc670deca6e07967ff6a44706))

## [0.6.0](https://github.com/dowhaus/kiosksync/compare/v0.5.0...v0.6.0) (2026-12-20)


### Features

* **syncer:** add manage_defaults and ignore opt-out mode ([#23](https://github.com/dowhaus/kiosksync/issues/23)) ([246afd1](https://github.com/dowhaus/kiosksync/commit/246afd14bdd8ac4fbad2da5b61b70532fe3670b2))

## [0.5.0](https://github.com/dowhaus/kiosksync/compare/v0.4.0...v0.5.0) (2026-12-20)


### Features

* **syncer:** support screen-size rules via GET /api/health ([#20](https://github.com/dowhaus/kiosksync/issues/20)) ([a3b4481](https://github.com/dowhaus/kiosksync/commit/a3b448126ca882075a3c5794ac256552ff38bcbc))

## [0.4.0](https://github.com/dowhaus/kiosksync/compare/v0.3.1...v0.4.0) (2026-12-20)


### Features

* **config:** resolve ${ENV_VAR} references in tablet settings ([#18](https://github.com/dowhaus/kiosksync/issues/18)) ([9a85cf2](https://github.com/dowhaus/kiosksync/commit/9a85cf205e7e6cff8de4708bf6d30e4ea97cef6d))

## [0.3.1](https://github.com/dowhaus/kiosksync/compare/v0.3.0...v0.3.1) (2026-12-19)


### Bug Fixes

* **config:** load flattened shared.* keys from appconf ([#16](https://github.com/dowhaus/kiosksync/issues/16)) ([bb55b57](https://github.com/dowhaus/kiosksync/commit/bb55b5761d1140372f6fcf018e99b249773e45e0))

## [0.3.0](https://github.com/dowhaus/kiosksync/compare/v0.2.2...v0.3.0) (2026-12-13)


### Features

* **cli:** configure SMTP summary mailer and email on dry-run drift ([#14](https://github.com/dowhaus/kiosksync/issues/14)) ([8762bac](https://github.com/dowhaus/kiosksync/commit/8762bacb4102d3fbc369055c357a090e5d35a562))

## [0.2.2](https://github.com/dowhaus/kiosksync/compare/v0.2.1...v0.2.2) (2026-12-12)


### Bug Fixes

* **deps:** update module github.com/dowhaus/apprun to v0.7.2 ([#12](https://github.com/dowhaus/kiosksync/issues/12)) ([395f175](https://github.com/dowhaus/kiosksync/commit/395f175d6be9d6ee013406a0e08d1ba40e7f83fd))

## [0.2.1](https://github.com/dowhaus/kiosksync/compare/v0.2.0...v0.2.1) (2026-12-11)


### Bug Fixes

* **deps:** update module github.com/dowhaus/appconf to v0.1.2 ([#9](https://github.com/dowhaus/kiosksync/issues/9)) ([d4e6c6b](https://github.com/dowhaus/kiosksync/commit/d4e6c6b6574d8ff13369f763b539bd14ff4a17e4))
* **deps:** update module github.com/dowhaus/apprun to v0.7.1 ([#10](https://github.com/dowhaus/kiosksync/issues/10)) ([e77d2ba](https://github.com/dowhaus/kiosksync/commit/e77d2bab4ceba7ba0ef0dde4e564a1a9de8008c4))

## [0.2.0](https://github.com/dowhaus/kiosksync/compare/v0.1.1...v0.2.0) (2026-12-11)


### Features

* **export:** add non-default unmanaged settings discovery and fix lint ([#7](https://github.com/dowhaus/kiosksync/issues/7)) ([49d754b](https://github.com/dowhaus/kiosksync/commit/49d754b3260f73d1b5b82fc6ac9732429ad864f7))

## [0.1.1](https://github.com/dowhaus/kiosksync/compare/v0.1.0...v0.1.1) (2026-12-11)


### Bug Fixes

* **deps:** update module github.com/dowhaus/apprun to v0.7.0 ([#5](https://github.com/dowhaus/kiosksync/issues/5)) ([95fa256](https://github.com/dowhaus/kiosksync/commit/95fa2568d6f60a66b94c136cba73b4b957827254))

## 0.1.0 (2026-12-09)


### Features

* add kiosksync CLI for Kiosk Satellite configuration ([2068a79](https://github.com/dowhaus/kiosksync/commit/2068a791d7416c7f68ba2f59c0a731ffeefddfd7))


### Bug Fixes

* **deps:** update module github.com/dowhaus/apprun to v0.6.0 ([#4](https://github.com/dowhaus/kiosksync/issues/4)) ([f8233cd](https://github.com/dowhaus/kiosksync/commit/f8233cd156617b79001fe59140a186d4ed8ee7d1))
* **deps:** update module github.com/dowhaus/sets to v0.2.1 ([#2](https://github.com/dowhaus/kiosksync/issues/2)) ([279a5a4](https://github.com/dowhaus/kiosksync/commit/279a5a4a9a6c7f832c8bd31fe369dfba5f9ebeac))
