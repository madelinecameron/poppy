VERIFY_DIR ?= .verify
VERIFY_SUMMARY := $(VERIFY_DIR)/summary.md

.PHONY: build test verify verify-full

build:
	go build -o $(VERIFY_DIR)/poppy ./cmd/poppy

test:
	go test ./...

# $(call verify_step,name,command): run command with its output in
# .verify/<name>.log, add a summary row, and stop on failure.
define verify_step
	@start=$$(date +%s); \
	if ( $(2) ) >$(VERIFY_DIR)/$(1).log 2>&1 </dev/null; then res=pass; else res=fail; fi; \
	printf '| %s | %s | %ss |\n' '$(1)' "$$res" "$$(( $$(date +%s) - start ))" >>$(VERIFY_SUMMARY); \
	echo "$$res  $(1)"; \
	if [ "$$res" = fail ]; then \
		tail -n 60 $(VERIFY_DIR)/$(1).log; \
		echo "verify: step '$(1)' failed; log in $(VERIFY_DIR)/$(1).log, summary in $(VERIFY_SUMMARY)"; \
		exit 1; \
	fi
endef

define verify_reset
	@rm -rf $(VERIFY_DIR) && mkdir -p $(VERIFY_DIR)
	@printf '| step | result | time |\n| --- | --- | --- |\n' >$(VERIFY_SUMMARY)
endef

# The smoke runs init, scan and status against a throwaway home with one repo.
SMOKE_ENV = HOME=$$h XDG_CONFIG_HOME=$$h/.config XDG_DATA_HOME=$$h/.local/share
define verify_fast
	$(call verify_step,format,out=$$(gofmt -l .) && test -z "$$out" || { echo "$$out"; exit 1; })
	$(call verify_step,vet,go vet ./...)
	$(call verify_step,test,$(MAKE) --no-print-directory test)
	$(call verify_step,build,$(MAKE) --no-print-directory build)
	$(call verify_step,smoke,set -e; p=$(abspath $(VERIFY_DIR))/poppy; h=$$(mktemp -d); trap 'rm -rf $$h' EXIT; \
		mkdir -p $$h/code && git -C $$h/code init -q smoke; \
		$(SMOKE_ENV) $$p init; $(SMOKE_ENV) $$p scan; $(SMOKE_ENV) $$p status)
endef

## verify: format, vet, tests, build, then a CLI smoke; writes .verify/summary.md
verify:
	$(verify_reset)
	$(verify_fast)
	@echo "verify passed; summary in $(VERIFY_SUMMARY)"

## verify-full: verify plus the secret scan CI runs
verify-full:
	$(verify_reset)
	$(verify_fast)
	$(call verify_step,secret-scan,gitleaks git --redact --no-banner .)
	@echo "verify-full passed; summary in $(VERIFY_SUMMARY)"
