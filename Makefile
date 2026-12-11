.PHONY: run fast test vet build deploy

# Play locally at http://localhost:8080
run:
	go run .

# Same, with matches fast-forwarded 4x for testing
fast:
	HLP_SPEED=4 go run .

test:
	go vet ./...
	go test ./...

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/hlp-game .

# Single machine on purpose: matches are held in memory.
deploy:
	fly deploy --ha=false
