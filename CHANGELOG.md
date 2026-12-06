# Changelog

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
