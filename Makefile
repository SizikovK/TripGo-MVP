-include .env
export

.PHONY: generate migrate migrate-up migrate-down migrate-status run test test-integration lint build psql docker-build docker-run

build:
	go build ./...

run:
	go run ./cmd/trip-service

test:
	go test -race -count=2 -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

test-integration:
	go test -race -tags integration -count=2 ./...

lint:
	go tool golangci-lint run

migrate: migrate-up

generate:
	go tool oapi-codegen -config api/oapi-codegen.yaml contracts/openapi/trip-service.openapi.yaml
	PATH="$$(dirname "$$(go tool -n protoc-gen-go)"):$$PATH" protoc --go_out=internal/generated --go_opt=paths=source_relative --plugin=protoc-gen-go="$$(go tool -n protoc-gen-go)" --go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative --plugin=protoc-gen-go-grpc="$$(go tool -n protoc-gen-go-grpc)" -I contracts/proto contracts/proto/trip/v1/trip_service.proto contracts/proto/push/v1/push.proto
	go generate ./internal/usecase/... ./internal/http/... ./internal/worker/... ./internal/grpc/... ./internal/consumer/... ./internal/infra/kafka/... ./internal/gateway/...

migrate-up:
	go tool goose -dir migrations postgres "$$DATABASE_URL" up

migrate-down:
	go tool goose -dir migrations postgres "$$DATABASE_URL" down

migrate-status:
	go tool goose -dir migrations postgres "$$DATABASE_URL" status

psql:
	psql "$$DATABASE_URL"

docker-build:
	docker build -t tripgo .

docker-run: docker-build
	docker run --rm --env-file .env -e HTTP_ADDR=:8080 -e DATABASE_URL="$$DOCKER_DATABASE_URL" -e OTEL_EXPORTER_OTLP_ENDPOINT="$$DOCKER_OTEL_EXPORTER_OTLP_ENDPOINT" -e PUSH_GRPC_ADDR="$$DOCKER_PUSH_GRPC_ADDR" -e BROKER_BROKERS="$$DOCKER_BROKER_BROKERS" -p 9091:9091 -p 8001:8080 tripgo
