#!/bin/bash
# connect-github.sh: lets the shop admin on this VPS publish products through each site's
# GitHub repository. Run as root; safe to run again.
#
#   sudo bash connect-github.sh                 # the four shops
#   sudo bash connect-github.sh belgae          # only some
#
# For each site it makes an SSH key that stays on this server and shows its public half, to add
# on GitHub as a deploy key of that one repository, with write access. Once GitHub accepts the
# key, it sets SHOP_GIT_REPO and SHOP_GIT_KEY in the site's .env and restarts the site. The site
# then keeps a copy of its source in /srv/sites/<site>/site-source.
# To undo: remove the two lines from .env, restart the site, delete the deploy key on GitHub.

set -euo pipefail

OWNER=CyrilGendarme
declare -A REPO=([belgae]=belgae-hugo [galleryminimalist]=galleryminimalist-hugo [graphein]=graphein-hugo [skarevolt]=skinhead-apparel-hugo)
ORDER=(belgae galleryminimalist graphein skarevolt)
ROOT=/srv/sites
RUN_AS=sitedeploy

log() { printf '\033[1m==> %s\033[0m\n' "$*"; }
warn() { printf '\033[33m!!  %s\033[0m\n' "$*"; }

[ "$(id -u)" = 0 ] || { echo "Run as root (sudo)." >&2; exit 1; }
command -v git >/dev/null || { echo "git is needed: apt install git" >&2; exit 1; }
[ $# -gt 0 ] && ORDER=("$@")

TMP=$(mktemp -d); trap 'rm -rf "$TMP"' EXIT
# github.com's host key, from https://api.github.com/meta
echo "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl" > "$TMP/known_hosts"
git init -q "$TMP/repo"
git -C "$TMP/repo" -c user.name=check -c user.email=check@localhost commit -q --allow-empty -m check
chmod -R a+rX "$TMP"; chown -R "$RUN_AS" "$TMP/repo"

# can_push SITE: does GitHub accept the site's key, with write access? (dry run: nothing is sent)
can_push() {
  sudo -u "$RUN_AS" env GIT_SSH_COMMAND="ssh -i $ROOT/$1/.github-key -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=20 -o StrictHostKeyChecking=yes -o UserKnownHostsFile=$TMP/known_hosts" \
    git -C "$TMP/repo" push -q --dry-run "git@github.com:$OWNER/${REPO[$1]}.git" HEAD:refs/heads/connect-check 2>"$TMP/err"
}

for site in "${ORDER[@]}"; do
  [ -n "${REPO[$site]:-}" ] || { warn "$site: unknown shop"; continue; }
  dir=$ROOT/$site; envf=$dir/.env
  [ -f "$envf" ] || { warn "$site: $envf is missing, skipped"; continue; }
  if [ ! -f "$dir/.github-key" ]; then
    sudo -u "$RUN_AS" ssh-keygen -q -t ed25519 -N "" -C "$site product editor (VPS)" -f "$dir/.github-key"
  fi
  until can_push "$site"; do
    log "$site: add this key on GitHub"
    echo "  1. Open  https://github.com/$OWNER/${REPO[$site]}/settings/keys/new"
    echo "  2. Title: VPS product editor"
    echo "  3. Key:"
    echo; cat "$dir/.github-key.pub"; echo
    echo "  4. Tick \"Allow write access\", then \"Add key\"."
    read -rp "  Press Enter when it is added (s = skip this site): " a </dev/tty || a=s
    [ "$a" = s ] && continue 2
    can_push "$site" && break
    warn "GitHub refused it: $(tail -n 2 "$TMP/err" | tr '\n' ' ')"
  done
  t=$(mktemp)
  grep -vE '^(SHOP_GIT_REPO|SHOP_GIT_KEY)=' "$envf" > "$t" || true
  printf 'SHOP_GIT_REPO=git@github.com:%s/%s.git\nSHOP_GIT_KEY=%s/.github-key\n' "$OWNER" "${REPO[$site]}" "$dir" >> "$t"
  if cmp -s "$t" "$envf"; then log "$site: already connected"; else
    cat "$t" > "$envf"        # keeps the owner and chmod 600 of .env
    systemctl restart "site-$site"
    log "$site: connected, restarted"
  fi
  rm -f "$t"
done
echo; echo "Done. In the admin, Products now opens the editor (the first time, give it a minute to fetch the files)."
