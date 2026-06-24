# Makefile — common tasks for the db-cloud-backup script
SHELL := /bin/bash
DIR   := $(shell pwd)

.PHONY: setup run cron-install cron-remove cron-show logs help

## setup       Install Python deps into a local .venv
setup:
	python3 -m venv .venv
	.venv/bin/pip install --upgrade pip -q
	.venv/bin/pip install -r requirements.txt
	@echo ""
	@echo "Done. Copy .env.example → .env and fill in your credentials."

## run         Run the backup immediately (loads .env automatically)
run:
	bash run.sh

## cron-install   Schedule the backup at midnight every day (current user's crontab)
cron-install:
	@ENTRY="0 0 * * * cd $(DIR) && bash run.sh >> $(DIR)/backup.log 2>&1"; \
	( crontab -l 2>/dev/null | grep -v "db-cloud-backup"; echo "$$ENTRY" ) | crontab -
	@echo "Cron job installed. Run 'make cron-show' to verify."

## cron-remove    Remove the cron job
cron-remove:
	( crontab -l 2>/dev/null | grep -v "db-cloud-backup" ) | crontab -
	@echo "Cron job removed."

## cron-show      Display current crontab
cron-show:
	crontab -l

## logs        Tail the backup log file
logs:
	tail -f backup.log

## help        Show this help
help:
	@grep -E '^## ' Makefile | sed 's/^## //'
