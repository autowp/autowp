[![Quality Gate Status](https://sonarcloud.io/api/project_badges/measure?project=autowp-helm&metric=alert_status)](https://sonarcloud.io/dashboard?id=autowp-helm)
[![Quality Gate Status](https://sonarcloud.io/api/project_badges/measure?project=autowp-frontend&metric=alert_status)](https://sonarcloud.io/dashboard?id=autowp-frontend)
[![Quality Gate Status](https://sonarcloud.io/api/project_badges/measure?project=autowp-goautowp&metric=alert_status)](https://sonarcloud.io/dashboard?id=autowp-goautowp)
[![Crowdin](https://badges.crowdin.net/autowp/localized.svg)](https://crowdin.com/project/autowp)
[![Go Report Card](https://goreportcard.com/badge/github.com/autowp/goautowp)](https://goreportcard.com/report/github.com/autowp/goautowp)

# Wheelsage.org / AutoWP.ru website sources

<https://wheelsage.org/>

<https://autowp.ru/>

======

## Local checks

Run `npm ci` in the repository root to install Commitlint, Buf and markdownlint.
Use `bash scripts/check-changes.sh origin/master` to check commit messages since
the given revision and compare the working copy of `spec.proto` with that revision.
The script requires the same `protoc` and Google API imports as `protoc.sh`.
In CI the script selects the merge request base or the previous push revision.

Run `go mod tidy -diff` in `goautowp/` to check the module files without rewriting
them. See [frontend checks](frontend/AGENTS.md) for the Angular and translation checks.

## API migration

[Поэтапный переход веб-интерфейса на JSON API](docs/json-api-migration.md)

## Credits

- [Dmitry P.](https://github.com/autowp)
- [Contributors](https://github.com/autowp/autowp/contributors)

## License

The MIT License (MIT). Please see [License File](https://github.com/autowp/autowp/blob/master/LICENSE) for more information.

<a href="https://angular.io/"><img alt="Angular" src="icons/angular.svg" height="60"></a>
<a href="https://www.jetbrains.com/webstorm/"><img alt="WebStorm" src="icons/webstorm.svg" height="60"></a>
<a href="https://www.jetbrains.com/go/"><img alt="GoLand" src="icons/goland.svg" height="60" ></a>
<a href="https://hub.docker.com/r/autowp/autowp-frontend"><img alt="Docker" src="icons/docker.png" height="60"></a>
<a href="https://crowdin.com/project/autowp"><img alt="Crowdin" src="icons/crowdin.svg" height="60"></a>
