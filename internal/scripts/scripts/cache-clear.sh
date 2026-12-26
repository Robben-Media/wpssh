#!/bin/bash
# cache-clear.sh — Full cache clear for wpgo.
# Executed via SSH stdin: bash -s
# Clears object cache, transients, rewrite rules, and plugin caches.
# Output: JSON with each step result.

results=""
overall="ok"
add_result() {
    local step="$1"
    local status="$2"
    if [ "$status" = "failed" ]; then
        overall="failed"
    fi
    if [ -n "$results" ]; then
        results="${results},"
    fi
    results="${results}{\"step\":\"${step}\",\"status\":\"${status}\"}"
}

# active exits 0 when the plugin is active, 1 when it is not, and 2 when wp could
# not tell. wp itself exits 1 for "no" and also for errors that it prints.
active() {
    local err code=0
    err=$(wp plugin is-active "$1" 2>&1 >/dev/null) || code=$?
    if [ "$code" -gt 1 ] || { [ "$code" -eq 1 ] && [[ $'\n'$err == *$'\nError:'* ]]; }; then
        return 2
    fi
    return "$code"
}

# Step 1: Flush object cache.
if wp cache flush 2>/dev/null; then
    add_result "cache_flush" "ok"
else
    add_result "cache_flush" "failed"
fi

# Step 2: Delete all transients.
if wp transient delete --all 2>/dev/null; then
    add_result "transient_delete" "ok"
else
    add_result "transient_delete" "failed"
fi

# Step 3: Flush rewrite rules.
if wp rewrite flush 2>/dev/null; then
    add_result "rewrite_flush" "ok"
else
    add_result "rewrite_flush" "failed"
fi

# Step 4: LiteSpeed Cache (if active).
active litespeed-cache
case $? in
0)
    if wp litespeed-purge all 2>/dev/null; then
        add_result "litespeed_purge" "ok"
    else
        add_result "litespeed_purge" "failed"
    fi
    ;;
1) add_result "litespeed_purge" "skipped" ;;
*) add_result "litespeed_purge" "failed" ;;
esac

# Step 5: WP Rocket (if active).
active wp-rocket
case $? in
0)
    if wp rocket clean --confirm 2>/dev/null; then
        add_result "wp_rocket_clean" "ok"
    else
        add_result "wp_rocket_clean" "failed"
    fi
    ;;
1) add_result "wp_rocket_clean" "skipped" ;;
*) add_result "wp_rocket_clean" "failed" ;;
esac

cat <<ENDJSON
{
  "status": "$overall",
  "steps": [$results]
}
ENDJSON
