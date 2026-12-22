.PHONY: build test testacc docs
build:
	go build ./...
test:
	go vet ./... && go test ./...
# Needs CLOUDVERG_API_URL, CLOUDVERG_API_KEY and CLOUDVERG_TEST_NETWORK for a test console.
testacc:
	TF_ACC=1 go test ./internal/provider -run '^TestAcc' -count=1 -v
docs:
	go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs@v0.25.0 generate --provider-name cloudverg
