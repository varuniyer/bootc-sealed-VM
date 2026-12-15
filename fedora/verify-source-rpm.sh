# rpmkeys verifies each source RPM using a private RPM database that holds only the expected key.
import_source_rpm_key() {
    mkdir /rpmkeys
    rpmkeys --dbpath /rpmkeys --import "$1"
}

verify_source_rpm() {
    rpmkeys --dbpath /rpmkeys --define '_pkgverify_level all' --checksig "$@"
}
