# --retry-all-errors covers the statuses that --retry leaves out, like 618.
fetch_url() { curl -sSfL --retry 3 --retry-all-errors "$@"; }
fetch_latest_release_tag() { fetch_url "https://api.github.com/repos/$1/releases/latest" | script-utils member-text tag_name; }
