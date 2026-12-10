.PHONY: dev deploy
# Development copy with live reload, separate from the installed hub.
dev:
	@./scripts/dev.sh
# Build everything and restart the installed hub; puts the old version back if it fails.
deploy:
	@./scripts/deploy.sh
