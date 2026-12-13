# rebuild_rpm runs rpmbuild as nobody, so a package's own build scripts cannot change the builder's
# tools. The build tree lies in this HOME, because nobody cannot enter root's.
export HOME=/builddir

# rebuild_rpm builds the binary packages of the spec $1 under the rpmbuild options in the remaining arguments.
# A source RPM's stored build requirements ignore definitions, so builddep reads the spec.
rebuild_rpm() {
    dnf -y -q builddep "${@:2}" "$1"
    chown -R nobody: "$HOME"
    setpriv --reuid=nobody --regid=nobody --clear-groups --no-new-privs rpmbuild --quiet -bb --nocheck "${@:2}" "$1"
}
