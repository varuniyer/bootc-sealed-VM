# The IMDS token reaches curl through its configuration on stdin, so it stays out of argv.
imds_url=http://169.254.169.254/latest
imds_token=$(curl -q -sSf -X PUT -H 'X-aws-ec2-metadata-token-ttl-seconds: 60' "$imds_url/api/token")
fetch_metadata() { printf 'header = "X-aws-ec2-metadata-token: %s"\n' "$imds_token" | curl -q -sSf -K - "$imds_url/meta-data/$1"; }
