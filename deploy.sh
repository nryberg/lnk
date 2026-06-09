#!/bin/bash

set -euo pipefail

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m'

log()     { echo -e "${BLUE}[$(date +'%Y-%m-%d %H:%M:%S')]${NC} $1"; }
success() { echo -e "${GREEN}✅ $1${NC}"; }
warning() { echo -e "${YELLOW}⚠️  $1${NC}"; }
error()   { echo -e "${RED}❌ $1${NC}"; exit 1; }

CONTAINER="${CONTAINER:-lnk}"
SSH="ssh root@${CONTAINER}"
SRC_DIR="/root/lnk-src"

COMMAND="${1:-help}"

show_help() {
    echo "🚀 lnk deploy — targets the '${CONTAINER}' small_machines container"
    echo ""
    echo "Usage: $0 [COMMAND]"
    echo ""
    echo "Commands:"
    echo "  deploy   - Sync source, build, restart"
    echo "  build    - Build only (no sync)"
    echo "  status   - Show service status"
    echo "  logs     - Follow service logs"
    echo "  restart  - Restart service"
    echo "  stop     - Stop service"
    echo "  backup   - Download links.db to ./backups/"
    echo "  help     - Show this help"
    echo ""
    echo "Container: root@${CONTAINER} (via Tailscale)"
}

deploy_source() {
    log "Syncing source to ${CONTAINER}:${SRC_DIR}…"
    rsync -avz --delete \
        --exclude='.git' \
        --exclude='deploy.env' \
        --exclude='*.log' \
        --exclude='backups' \
        ./ "root@${CONTAINER}:${SRC_DIR}/"
    success "Source synced"
}

install_service() {
    log "Installing systemd service…"
    $SSH bash << 'EOF'
cat > /etc/systemd/system/lnk.service << 'UNIT'
[Unit]
Description=lnk link forwarder
After=network.target

[Service]
ExecStart=/usr/local/bin/lnk
WorkingDirectory=/root/lnk-src/cmd/server
Restart=always
Environment=PORT=80
Environment=DATA_DIR=/root/lnk-data

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
EOF
    success "Service installed"
}

build_app() {
    log "Building on ${CONTAINER}…"
    $SSH build-lnk
    success "Build complete"
}

case "$COMMAND" in
    "deploy")
        deploy_source
        install_service
        build_app
        log "Restarting service…"
        $SSH systemctl restart lnk
        $SSH systemctl status lnk --no-pager
        success "Deployed"
        ;;
    "build")
        build_app
        $SSH systemctl restart lnk
        success "Built and restarted"
        ;;
    "status")
        $SSH systemctl status lnk --no-pager
        ;;
    "logs")
        $SSH journalctl -u lnk -f
        ;;
    "restart")
        $SSH systemctl restart lnk
        success "Restarted"
        ;;
    "stop")
        $SSH systemctl stop lnk
        success "Stopped"
        ;;
    "backup")
        mkdir -p backups
        STAMP=$(date +%Y%m%d-%H%M%S)
        scp "root@${CONTAINER}:/root/lnk-data/links.db" "backups/links-${STAMP}.db"
        success "Saved to backups/links-${STAMP}.db"
        ;;
    "help")
        show_help
        ;;
    *)
        warning "Unknown command: $COMMAND"
        show_help
        exit 1
        ;;
esac
