SHELL := /bin/sh
.DEFAULT_GOAL := dev

LOCAL := dev down migrate sync-catalog recover-admin status cleanup
CHECKS := generate check-generated lint typecheck test test-integration test-contract test-e2e test-performance build verify-base verify-release verify-extensions verify-device verify
.PHONY: $(LOCAL) $(CHECKS)
$(LOCAL):
	@echo "[$@]"
	@sh tools/dev.sh $@
$(CHECKS):
	@echo "[$@]"
	@sh tools/check.sh $@
