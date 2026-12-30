# Changelog

## [1.0.4](https://github.com/gtriggiano/tessera/compare/v1.0.3...v1.0.4) (2026-12-30)


### Bug Fixes

* report a file that changes during a check as one failure ([#50](https://github.com/gtriggiano/tessera/issues/50)) ([4d4743d](https://github.com/gtriggiano/tessera/commit/4d4743d0224b784710ea3fdfd704d459ff374b12))


### Dependencies

* bump cel.dev/cel-go from 0.33.4 to 0.33.5 ([#43](https://github.com/gtriggiano/tessera/issues/43)) ([b9100a6](https://github.com/gtriggiano/tessera/commit/b9100a6d7af4aa52465a12af6ff623c571ac4551))
* bump github.com/gaissmai/bart from 0.30.0 to 0.31.2 ([#45](https://github.com/gtriggiano/tessera/issues/45)) ([00796b9](https://github.com/gtriggiano/tessera/commit/00796b95902ceaddba0fb221f63d1d9a6ac0a661))
* bump github.com/monperrus/crawler-user-agents from 1.89.0 to 1.99.0 ([#41](https://github.com/gtriggiano/tessera/issues/41)) ([a705b67](https://github.com/gtriggiano/tessera/commit/a705b6787a7654d6d9e4e37a480e8435f593bfa7))

## [1.0.3](https://github.com/gtriggiano/tessera/compare/v1.0.2...v1.0.3) (2026-12-19)


### Dependencies

* bump github.com/oschwald/maxminddb-golang/v2 from 2.9.1 to 2.10.0 ([#37](https://github.com/gtriggiano/tessera/issues/37)) ([6008057](https://github.com/gtriggiano/tessera/commit/6008057e393b13f8a69849c9d9c715e34301b404))
* bump golang.org/x/net from 0.64.0 to 0.65.0 ([#31](https://github.com/gtriggiano/tessera/issues/31)) ([23f2409](https://github.com/gtriggiano/tessera/commit/23f2409b8b57c4400a4aebd72ef8a4c69f72a9c5))
* bump google.golang.org/grpc from 1.85.0 to 1.86.0 ([#29](https://github.com/gtriggiano/tessera/issues/29)) ([7a469f6](https://github.com/gtriggiano/tessera/commit/7a469f61bef70384503ebafca47917067ac7c97b))

## [1.0.2](https://github.com/gtriggiano/tessera/compare/v1.0.1...v1.0.2) (2026-12-15)


### Dependencies

* bump github.com/monperrus/crawler-user-agents from 1.86.0 to 1.89.0 ([#23](https://github.com/gtriggiano/tessera/issues/23)) ([16d44d9](https://github.com/gtriggiano/tessera/commit/16d44d999dda617f817c88dc542727e64b14f5a2))
* bump Go to 1.27.5 and golang.org/x/net to 0.64.0 ([#26](https://github.com/gtriggiano/tessera/issues/26)) ([3d5406b](https://github.com/gtriggiano/tessera/commit/3d5406bcfda925d4c15dc31d56278a7665f48499))

## [1.0.1](https://github.com/gtriggiano/tessera/compare/v1.0.0...v1.0.1) (2026-12-06)


### Dependencies

* bump github.com/monperrus/crawler-user-agents from 1.79.0 to 1.86.0 ([#18](https://github.com/gtriggiano/tessera/issues/18)) ([cba35d1](https://github.com/gtriggiano/tessera/commit/cba35d1bbd803a84adaacb44b05f7922e68f107b))

## 1.0.0 (2026-12-03)


### Features

* answer Envoy authorization checks with tessera serve ([2a85226](https://github.com/gtriggiano/tessera/commit/2a852263cb30830fccc2f887f96b62199ac15321))
* **config:** read the configuration file, with config validate and config print ([a9ffba7](https://github.com/gtriggiano/tessera/commit/a9ffba7575e590a92309c65bebc55b79d90905d6))
* decide requests with ordered rules written in CEL ([4f96cd2](https://github.com/gtriggiano/tessera/commit/4f96cd2b6236d979ecd58507e4380c79359055a5))
* enrich decisions with MMDB databases and declared upstream headers ([19c3319](https://github.com/gtriggiano/tessera/commit/19c331960c1e0fff9192addafa81182388c7fc60))
* match requests against sets of networks, AS numbers and strings ([b238a02](https://github.com/gtriggiano/tessera/commit/b238a02fa059ae1ae7fa55c8ed0afb6f523695ad))
* **metrics:** add user-defined metrics with labels from expressions ([04fba3e](https://github.com/gtriggiano/tessera/commit/04fba3ef9b4130696f93b137ec08369477dabe5f))
* recognize the client software and match locations in geographic areas ([9676751](https://github.com/gtriggiano/tessera/commit/9676751f9e21b92df83fb0f6d37f411717fb2c44))
* serve the gRPC listener over TLS, with client certificates and certificates rotated without a restart ([11c05ed](https://github.com/gtriggiano/tessera/commit/11c05edcbab3def5300272e2c7dfe0ade6430823))
