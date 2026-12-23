# sources_hash prints a digest of the Go release $1 and the commit of each later argument, a clone. The test
# instance's verdict names it, so a build takes only a verdict on the sources that it builds.
sources_hash() {
    local clone
    {
        echo "$1"
        for clone in "${@:2}"; do git -C "$clone" rev-parse HEAD || return 1; done
    } | sha256sum | cut -d' ' -f1
}
