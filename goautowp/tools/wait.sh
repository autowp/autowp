#!/bin/sh

set -e

dockerize -wait tcp://localhost:5672 -timeout 30s
dockerize -wait tcp://localhost:5432 -timeout 30s
dockerize -wait tcp://localhost:6379 -timeout 30s
dockerize -wait http://localhost:8081/realms/autowp/protocol/openid-connect/certs -timeout 120s
