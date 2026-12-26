#!/bin/bash
# health-check.sh — Full site health check for wpgo.
# Executed via SSH stdin: bash -s
# Output: JSON object with all health metrics.

set -e

# sed works on one line at a time, so join all lines before escaping the breaks.
json_escape() {
    printf '%s' "$1" | sed -e ':a' -e '$!{N;ba' -e '}' -e 's/\\/\\\\/g; s/"/\\"/g; s/\t/\\t/g; s/\r/\\r/g; s/\n/\\n/g'
}

# count and list print what a wp command answered, or null when it failed or
# answered something else, so that a failure does not look like "none". list only
# checks that the answer starts with "[", not that it is a complete JSON array.
count() {
    local out
    if out=$("$@" 2>/dev/null) && [[ $out =~ ^[0-9]+$ ]]; then
        echo "$out"
    else
        echo null
    fi
}
list() {
    local out
    if ! out=$("$@" 2>/dev/null); then
        echo null
    elif [ -z "$out" ]; then
        echo "[]" # Some wp versions print nothing for an empty list.
    elif [[ $out == "["* ]]; then
        echo "$out"
    else
        echo null
    fi
}

# measure prints the last line of what a command measured, or unknown when it
# failed, because it may then have printed only part of a value.
measure() {
    local out
    if out=$("$@" 2>/dev/null) && [ -n "$out" ]; then
        echo "${out##*$'\n'}"
    else
        echo unknown
    fi
}

core_version=$(wp core version 2>/dev/null || echo "unknown")

core_update=$(list wp core check-update --format=json)

# Plugin summary
plugin_count=$(count wp plugin list --format=count)
plugin_update_count=$(count wp plugin list --update=available --format=count)

# Theme summary
theme_count=$(count wp theme list --format=count)
active_theme=$(wp theme list --status=active --field=name 2>/dev/null || echo "unknown")

# Database
db_size=$(measure wp db size --size_format=mb)
table_count=$(count wp db tables --format=count)
db_prefix=$(wp db prefix 2>/dev/null || echo "unknown")

# Admin users
admin_count=$(count wp user list --role=administrator --format=count)
admin_list=$(list wp user list --role=administrator --fields=ID,user_login,user_email --format=json)

# Cron
cron_test="ok"
wp cron test >/dev/null 2>&1 || cron_test="failed"

site_url=$(wp option get siteurl 2>/dev/null || echo "unknown")
home_url=$(wp option get home 2>/dev/null || echo "unknown")

php_version=$(wp eval "echo phpversion();" 2>/dev/null || echo "unknown")

# Disk usage (WordPress directory)
disk_usage=$(measure du -sh . | cut -f1)

cat <<ENDJSON
{
  "core_version": "$(json_escape "$core_version")",
  "core_updates": $core_update,
  "plugin_count": $plugin_count,
  "plugin_updates_available": $plugin_update_count,
  "theme_count": $theme_count,
  "active_theme": "$(json_escape "$active_theme")",
  "db_size": "$(json_escape "$db_size")",
  "db_table_count": $table_count,
  "db_prefix": "$(json_escape "$db_prefix")",
  "admin_count": $admin_count,
  "admin_users": $admin_list,
  "cron_status": "$cron_test",
  "site_url": "$(json_escape "$site_url")",
  "home_url": "$(json_escape "$home_url")",
  "php_version": "$(json_escape "$php_version")",
  "disk_usage": "$(json_escape "$disk_usage")"
}
ENDJSON
