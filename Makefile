PYTHON ?= python3
ARGS ?=
APP ?=
REPO_ROOT := $(patsubst %/,%,$(dir $(abspath $(lastword $(MAKEFILE_LIST)))))
CLI := "$(REPO_ROOT)/icarus"

.PHONY: build init start stop restart status install install-dev install-commands install-agent install-tui agent agent-logs tui webui-up webui-down webui-logs test test-cli test-agent typecheck-agent check-package-agent test-tui test-backend test-icarus-mem test-sdk test-webui

build:
	bash "$(REPO_ROOT)/cli/build.sh"

init start stop restart status:
	$(CLI) $@ $(APP) $(ARGS)

install: init

install-dev:
	bash "$(REPO_ROOT)/apps/agent/scripts/install.sh" --dev
	bash "$(REPO_ROOT)/apps/tui/scripts/install.sh" --dev

install-commands:
	"$(REPO_ROOT)/scripts/install-commands.sh"

install-agent install-tui:
	bash "$(REPO_ROOT)/apps/$(subst install-,,$@)/scripts/install.sh" $(ARGS)

agent:
	$(CLI) start agent

agent-logs webui-logs:
	$(CLI) logs $(subst -logs,,$@) $(ARGS)

tui:
	$(CLI) tui $(ARGS)

webui-up:
	$(CLI) start webui

webui-down:
	$(CLI) stop webui

test:
	"$(REPO_ROOT)/scripts/test.sh"

test-cli:
	"$(REPO_ROOT)/apps/agent/.venv/bin/python" -m pytest cli/test scripts/tests -q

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

test-sdk:
	GOWORK=off go -C "$(REPO_ROOT)/sdk/go" test -mod=readonly ./...
	go -C "$(REPO_ROOT)/templates/service-go" test -mod=readonly ./...

test-webui:
	"$(REPO_ROOT)/apps/agent/.venv/bin/python" "$(REPO_ROOT)/apps/webui/scripts/test.py" $(ARGS)
