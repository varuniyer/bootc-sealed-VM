#!/usr/bin/env bash
# Publishes the GitHub release of a pushed image to the GitHub repository $1, numbered after its latest one. $2 holds
# "dependency <name> <version>" and "package <source> <version>" lines, and $3 on are clones, the tagged one first.
set -euo pipefail
# The GitHub token arrives on stdin, which keeps it out of argv. An empty stdin means that no token is stored.
# Each gh call takes the token, so it stays an unexported variable.
read -r token || :
if [ -z "$token" ]; then
    echo "Parameter Store holds no GitHub token, so the build publishes no release."
    exit 0
fi
repository=$1 image_inputs=$2
shift 2
working=$(mktemp -d)

previous=$(GH_TOKEN=$token gh release list --repo "$repository" --exclude-drafts --exclude-pre-releases --limit 1 | cut -f3)
# A release's tag is v<number>, and an empty $previous gives v1.
tag=v$((${previous#v} + 1))

# inputs.txt is the release's asset, which the next release compares with.
cp "$image_inputs" "$working/inputs.txt"
names=() clone_commits=()
for clone in "$@"; do
    path=$(realpath "$clone")
    commit=$(git -C "$clone" rev-parse HEAD)
    names+=("${path##*/}") clone_commits+=("$commit")
    echo "repository ${path##*/} $commit" >> "$working/inputs.txt"
done

# GitHub renders the character references as &, <, and @, so a commit's subject adds no markup and mentions no one.
# list_dependencies prints "<type>/<name> <version>" for each input of the inputs file $1 other than a clone.
list_dependencies() { awk '$1 != "repository" { print $1 "/" $2, $3 }' "$1" | LC_ALL=C sort -u; }

if [ -z "$previous" ]; then
    echo "[Initial Release](https://github.com/$repository/blob/$tag/README.md)" > "$working/notes.md"
else
    GH_TOKEN=$token gh release download "$previous" --repo "$repository" --pattern inputs.txt --dir "$working/previous"
    index=0
    for clone in "$@"; do
        name=${names[index]} commit=${clone_commits[index]}
        index=$((index + 1))
        old_commit=$(awk -v name="$name" '$1 == "repository" && $2 == name { print $3 }' "$working/previous/inputs.txt")
        if [ -n "$old_commit" ] && git -C "$clone" cat-file -e "$old_commit^{commit}" 2>/dev/null; then
            bullets=$(git -C "$clone" log --no-merges --reverse --format="$name: %s (%h)" "$old_commit..$commit")
            [ -z "$bullets" ] || sed 's/&/\&amp;/g; s/</\&lt;/g; s/@/\&#64;/g; s/^/- /' <<< "$bullets"
        else
            echo "- $name: the history since the previous release is unavailable, and the image builds commit $commit."
        fi
    done > "$working/notes.md"
    # set -e misses a failure inside a process substitution, so each list takes a line of its own.
    old_dependencies=$(list_dependencies "$working/previous/inputs.txt")
    new_dependencies=$(list_dependencies "$working/inputs.txt")
    changes=$(LC_ALL=C join -a 1 -a 2 -e none -o 0,1.2,2.2 <(printf '%s\n' "$old_dependencies") <(printf '%s\n' "$new_dependencies"))
    while read -r key old_version new_version; do
        [ "$old_version" != "$new_version" ] || continue
        dependency=${key#*/}
        if [ "$new_version" = none ]; then
            echo "- The image no longer includes $dependency $old_version."
            continue
        fi
        case $key in
            dependency/Go) link="[release notes](https://go.dev/doc/devel/release#$new_version)" ;;
            dependency/Caddy) link="[release notes](https://github.com/caddyserver/caddy/releases/tag/$new_version)" ;;
            dependency/Tailscale) link="[release notes](https://tailscale.com/changelog)" ;;
            package/bootc) link="[release notes](https://github.com/bootc-dev/bootc/releases/tag/v${new_version%-*})" ;;
            *) link="[Fedora update](https://bodhi.fedoraproject.org/updates/?builds=$dependency-$new_version)" ;;
        esac
        if [ "$old_version" = none ]; then
            echo "- The image now includes $dependency $new_version ($link)."
        else
            echo "- $dependency changed from $old_version to $new_version ($link)."
        fi
    done <<< "$changes" >> "$working/notes.md"
fi

# GitHub takes at most 125000 characters of notes, which a Fedora mass rebuild can pass.
# The size takes a line of its own, so that a failure of stat stops the script.
size=$(stat -c %s "$working/notes.md")
if ((size > 125000)); then
    head -c 120000 "$working/notes.md" | sed '$d' > "$working/cut.md"
    echo "- These notes stop at GitHub's length limit, and inputs.txt holds every version." >> "$working/cut.md"
    mv "$working/cut.md" "$working/notes.md"
fi
GH_TOKEN=$token gh release create "$tag" "$working/inputs.txt" --repo "$repository" --target "${clone_commits[0]}" --title "$tag" --notes-file "$working/notes.md"
