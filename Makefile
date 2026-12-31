PROTO_DIR := pkg/authzcache/proto/v1
OPENAPI_FILE := $(PROTO_DIR)/doc/authzcache.openapi.yaml

# version and folder of a module in go.mod
modver = $(shell go list -m -f '{{.Version}}' $(1))
moddir = $(shell go list -m -f '{{.Dir}}' $(1))

.PHONY: help test lint build install-proto proto openapi

help: ## Show this help
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "\033[36m%-15s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

test: ## Run all tests
	go test -race ./...

lint: ## Run the linters and the secrets check
	./.hooks/pre-commit

build: ## Build the Docker image, CI_READ_COMMON is a GitHub token that can read the descope modules
	docker build --secret id=github_token,env=CI_READ_COMMON --build-arg repo_name=authzcache --build-arg build_dir=cmd/authzcache/main.go --build-arg port=8189 --build-arg GIT_SHA=$(shell git rev-parse HEAD) -t authzcache .

install-proto: ## Install the protoc plugins
	go install google.golang.org/protobuf/cmd/protoc-gen-go@$(call modver,google.golang.org/protobuf)
	go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
	go install github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-grpc-gateway@$(call modver,github.com/grpc-ecosystem/grpc-gateway/v2)
	go install github.com/google/gnostic/cmd/protoc-gen-openapi@$(call modver,github.com/google/gnostic)
	go install github.com/descope/protoc-gen-validate@$(call modver,github.com/descope/protoc-gen-validate)

PROTOC = protoc -I $(PROTO_DIR) \
	-I $(call moddir,github.com/google/gnostic) \
	-I $(call moddir,github.com/google/gnostic)/cmd/protoc-gen-openapi/examples \
	-I $(call moddir,github.com/descope/protoc-gen-validate)/proto

proto: ## Generate the Go code from the proto files
	$(PROTOC) \
	--go_out=$(PROTO_DIR) --go_opt=paths=source_relative \
	--go-grpc_out=$(PROTO_DIR) --go-grpc_opt=paths=source_relative \
	--grpc-gateway_out=allow_repeated_fields_in_body=true:$(PROTO_DIR) --grpc-gateway_opt=paths=source_relative \
	--validate_out=$(PROTO_DIR) --validate_opt=paths=source_relative \
	$(PROTO_DIR)/*.proto

openapi: ## Generate the OpenAPI file, for Descope developers only: the last step is an internal tool
	$(PROTOC) --openapi_out=$(PROTO_DIR)/doc \
	--openapi_opt=fq_schema_naming=true --openapi_opt=default_response=false --openapi_opt=enum_type=string \
	$(PROTO_DIR)/*.proto
	mv $(PROTO_DIR)/doc/openapi.yaml $(OPENAPI_FILE)
	go run github.com/descope/backend/common/cmd/openapi-enrich@main $(OPENAPI_FILE)
