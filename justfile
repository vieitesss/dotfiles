alias i := install
alias nvim := update_neovim

_default:
    just -l

install *args="":
    ./install.sh {{args}}

check:
    ./scripts/check-shell.sh
    ./scripts/check-skills
    ./tests/install.test.sh
    ./tests/tmux-sandbox.test.sh
    ./tests/system-appearance.test.sh
    cd subagent && test -z "$(gofmt -l .)" || { echo "gofmt needed in subagent/" >&2; exit 1; }
    cd subagent && go vet ./...
    cd subagent && go test ./...
    ./tests/doctor.test.sh
    ./tests/rex-db.test.sh
    node --test tests/compact-tools.test.mjs
    node --test tests/hide-thinking-label.test.mjs
    node --test tests/program-resume.test.mjs
    ./tests/program-resume-report.test.sh
    bash ./tests/clockify-fill.test.sh
    cd agents/skills/review-github-pr-comments/scripts && if [ -d node_modules ]; then npm test; else npm ci && npm test; fi

doctor:
    ./scripts/doctor

update_neovim *args="":
    ./scripts/update-nvim-nightly.sh {{args}}
