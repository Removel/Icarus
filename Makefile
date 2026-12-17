PYTHON ?= python3
ARGS ?=
APP ?=
REPO_ROOT := $(patsubst %/,%,$(dir $(abspath $(lastword $(MAKEFILE_LIST)))))

.PHONY: install install-dev install-commands install-agent install-tui start stop status agent agent-logs tui webui-up webui-down webui-logs test test-agent typecheck-agent check-package-agent test-tui test-backend test-icarus-mem test-webui

install:
	PYTHON="$(PYTHON)" "$(REPO_ROOT)/bin/icarus" install $(APP)

install-dev:
	PYTHON="$(PYTHON)" "$(REPO_ROOT)/bin/icarus" install $(APP) --dev

install-commands:
	"$(REPO_ROOT)/scripts/install-commands.sh"

install-agent:
	PYTHON="$(PYTHON)" "$(REPO_ROOT)/bin/icarus" install agent

install-tui:
	PYTHON="$(PYTHON)" "$(REPO_ROOT)/bin/icarus" install tui

start:
	"$(REPO_ROOT)/bin/icarus" start $(APP) $(ARGS)

stop:
	"$(REPO_ROOT)/bin/icarus" stop $(APP)

status:
	"$(REPO_ROOT)/bin/icarus" status $(APP)

agent:
	"$(REPO_ROOT)/bin/icarus" start agent

agent-logs:
	"$(REPO_ROOT)/bin/icarus" logs agent

tui:
	"$(REPO_ROOT)/bin/icarus" tui $(ARGS)

webui-up:
	"$(REPO_ROOT)/bin/icarus" start webui

webui-down:
	"$(REPO_ROOT)/bin/icarus" stop webui

webui-logs:
	"$(REPO_ROOT)/bin/icarus" logs webui

test:
	"$(REPO_ROOT)/scripts/test.sh"

test-agent:
	"$(REPO_ROOT)/apps/agent/scripts/test.sh"

typecheck-agent:
	bash "$(REPO_ROOT)/apps/agent/scripts/typecheck.sh"

check-package-agent:
	bash "$(REPO_ROOT)/apps/agent/scripts/check-package.sh"

test-tui:
	"$(REPO_ROOT)/apps/tui/scripts/test.sh"

test-backend:
	go -C "$(REPO_ROOT)/apps/backend" test ./...

test-icarus-mem:
	go -C "$(REPO_ROOT)/apps/icarus-mem" test ./...

test-webui:
	"$(REPO_ROOT)/apps/agent/.venv/bin/python" "$(REPO_ROOT)/apps/webui/scripts/test.py" $(ARGS)
