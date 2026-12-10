PREFIX ?= $(HOME)/.local
BIN_DIR := $(PREFIX)/bin
REPO_DIR := $(CURDIR)
WRAPPER := $(REPO_DIR)/hummingbird.sh
BINARY := hummingbird

.PHONY: build install install-bin install-shell uninstall test clean

build:
	go build -o $(BINARY) .

install: install-bin install-shell

install-bin: build
	mkdir -p "$(BIN_DIR)"
	install -m 0755 $(BINARY) "$(BIN_DIR)/$(BINARY)"
	@echo "Installed $(BIN_DIR)/$(BINARY)"

install-shell:
	@shell_name="$$(basename "$${SHELL:-/bin/zsh}")"; \
	case "$$shell_name" in \
		zsh)  rc_file="$(HOME)/.zshrc" ;; \
		bash) rc_file="$(HOME)/.bashrc" ;; \
		*)    rc_file="$(HOME)/.profile" ;; \
	esac; \
	touch "$$rc_file"; \
	updated=0; \
	if ! grep -qF "$(BIN_DIR)" "$$rc_file"; then \
		printf '\n# added by hummingbird installer\nexport PATH="%s:$$PATH"\n' "$(BIN_DIR)" >> "$$rc_file"; \
		echo "Added $(BIN_DIR) to PATH in $$rc_file"; \
		updated=1; \
	fi; \
	if ! grep -qF "$(WRAPPER)" "$$rc_file"; then \
		printf '\n# hummingbird shell integration\nsource "%s"\n' "$(WRAPPER)" >> "$$rc_file"; \
		echo "Added wrapper sourcing to $$rc_file"; \
		updated=1; \
	fi; \
	if [ "$$updated" -eq 1 ]; then \
		echo "Reload your shell with: source $$rc_file"; \
	else \
		echo "Shell integration already configured in $$rc_file"; \
	fi

uninstall:
	rm -f "$(BIN_DIR)/$(BINARY)"
	@echo "Removed $(BIN_DIR)/$(BINARY)"

test:
	go test -v ./...

clean:
	rm -f $(BINARY)
