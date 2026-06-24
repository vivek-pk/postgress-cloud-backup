BINARY  := backup
LDFLAGS := -ldflags="-s -w"   # strip debug info → smaller binary
DIR     := $(shell pwd)

.PHONY: build build-linux build-linux-arm64 run cron-install cron-remove cron-show logs clean help

## build              Build for the current machine (dev/test)
build:
	go build $(LDFLAGS) -o $(BINARY) .

## build-linux        Cross-compile for Linux x86-64 (most cloud servers)
build-linux:
	GOOS=linux GOARCH=amd64 go build $(LDFLAGS) -o $(BINARY)-linux-amd64 .

## build-linux-arm64  Cross-compile for Linux ARM64 (Graviton, Raspberry Pi, etc.)
build-linux-arm64:
	GOOS=linux GOARCH=arm64 go build $(LDFLAGS) -o $(BINARY)-linux-arm64 .

## run                Run backup locally (loads .env automatically)
run: build
	bash run.sh

## cron-install       Schedule midnight backup (writes to backup.log in this folder)
cron-install:
	@ENTRY="0 0 * * * cd $(DIR) && bash run.sh >> $(DIR)/backup.log 2>&1"; \
	( crontab -l 2>/dev/null | grep -v "go-backup"; echo "$$ENTRY" ) | crontab -
	@echo "Cron job installed. Verify with: make cron-show"

## cron-remove        Remove the cron job
cron-remove:
	( crontab -l 2>/dev/null | grep -v "go-backup" ) | crontab -
	@echo "Cron job removed."

## cron-show          Show current crontab
cron-show:
	crontab -l

## logs               Tail the log file
logs:
	tail -f backup.log

## clean              Remove built binaries
clean:
	rm -f $(BINARY) $(BINARY)-linux-amd64 $(BINARY)-linux-arm64

## help               Show this help
help:
	@grep -E '^## ' Makefile | sed 's/^## //'
