VINCULUM ?= ../vinculum/bin/vinculum
VINCULUM_PYTHON ?= /usr/bin/python3.14
export VINCULUM_PYTHON

.PHONY: plan status
plan:
	@test -n "$(DATABASE)" -a -n "$(RUN_ID)" -a -n "$(PROVIDERS)" || (echo "Set DATABASE outside source, fresh RUN_ID and installed pinned PROVIDERS"; exit 1)
	$(VINCULUM) workflow plan --database "$(DATABASE)" --id "$(RUN_ID)" --file engineering/session.json --providers "$(PROVIDERS)"
status:
	@test -n "$(DATABASE)" -a -n "$(RUN_ID)"
	$(VINCULUM) workflow status --database "$(DATABASE)" --id "$(RUN_ID)"
