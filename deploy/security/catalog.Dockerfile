# MongoDB 7.0.50 for the standalone Linux/amd64 catalog. Build with no context.
FROM mongo:7@sha256:1a9a2788f42f574f0f937c9c0c981fe84140a2b6bcb2777d9edcb7896ef19b97 AS catalog

# Ubuntu Jammy security updates, pinned independently of the moving archive.
ADD --checksum=sha256:9ee418dd0a499842f5b59f9698c49ed7a94e2e10b0ca6110563a6ab7a0f9e44a https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/g/glibc/libc6_2.35-0ubuntu3.19_amd64.deb /tmp/libc6.deb
ADD --checksum=sha256:5b5178221c28a21b9b9a5e7e2c0f47b09c616bd7a66890a472397e2c6e1586b5 https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/g/glibc/libc-bin_2.35-0ubuntu3.19_amd64.deb /tmp/libc-bin.deb
ADD --checksum=sha256:9635868a03bc5bf8bd575f0b4563ea2e1203a2e325c30cfe8abe6eef1c9dcd7a https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/g/gcc-12/gcc-12-base_12.3.0-1ubuntu1~22.04.5_amd64.deb /tmp/gcc-12-base.deb
ADD --checksum=sha256:623ac982d7dbac4c0bcb6406d1485fd50e3218aaf551bc23bf7f17a7b903ccbd https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/j/jq/jq_1.6-2.1ubuntu3.4_amd64.deb /tmp/jq.deb
ADD --checksum=sha256:66dce58e45ff95a9c2103a5f69a972a8c40313b0b3f84ef395e476872144f137 https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/c/curl/libcurl4_7.81.0-1ubuntu1.32_amd64.deb /tmp/libcurl4.deb
ADD --checksum=sha256:16e4a9793366f7167d7ffcb48045a65e976b4107a6393900d5a9bcdee97509b6 https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/g/gcc-12/libgcc-s1_12.3.0-1ubuntu1~22.04.5_amd64.deb /tmp/libgcc-s1.deb
ADD --checksum=sha256:e6046b05a47c4a0a052b4a186d163a195b274cc7e18884868c0c10c8cac7f89a https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/k/krb5/libgssapi-krb5-2_1.19.2-2ubuntu0.13_amd64.deb /tmp/libgssapi-krb5-2.deb
ADD --checksum=sha256:590ee37e9b8f9badf801c8e33b102d0101d509ce47a74df14befe52024dbdb07 https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/j/jq/libjq1_1.6-2.1ubuntu3.4_amd64.deb /tmp/libjq1.deb
ADD --checksum=sha256:a71527b693defa094b0b8f4e66cfe4885dfe6b42f940883928719ec96a02cb1a https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/k/krb5/libk5crypto3_1.19.2-2ubuntu0.13_amd64.deb /tmp/libk5crypto3.deb
ADD --checksum=sha256:b0839fbdc8ba52b961401d2cdcbbcc428cccd84e28564c4e013af8f3c2ff6c3a https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/k/krb5/libkrb5-3_1.19.2-2ubuntu0.13_amd64.deb /tmp/libkrb5-3.deb
ADD --checksum=sha256:e2b5740c523005c9cc32b5e8721d8b43785aeae1e21cbe9f0c050d078d57f476 https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/k/krb5/libkrb5support0_1.19.2-2ubuntu0.13_amd64.deb /tmp/libkrb5support0.deb
ADD --checksum=sha256:fadf50ce81b1135f6864183afe1aa6da616b816fde3912265a12fa63cda32f3a https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/n/ncurses/libncurses6_6.3-2ubuntu0.4_amd64.deb /tmp/libncurses6.deb
ADD --checksum=sha256:ebc7d404f5b2c36309b7e1d717a4f75c901fdc566c2ac676511c390d5ee7fc38 https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/n/ncurses/libncursesw6_6.3-2ubuntu0.4_amd64.deb /tmp/libncursesw6.deb
ADD --checksum=sha256:b8ace115e360edf9e1da646a5a3c8f5fa8f721b9db613081a81634039b7a868e https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/o/openssl/libssl3_3.0.2-0ubuntu1.31_amd64.deb /tmp/libssl3.deb
ADD --checksum=sha256:56e588bb53564be62797ea22b8376abf69413bf736b6161f5fc69df291da8932 https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/g/gcc-12/libstdc++6_12.3.0-1ubuntu1~22.04.5_amd64.deb /tmp/libstdc++6.deb
ADD --checksum=sha256:6f838f7a505210f1e7dfb779714aecbed5e14a1855aebe3e10ad8ed3077f883d https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/n/ncurses/libtinfo6_6.3-2ubuntu0.4_amd64.deb /tmp/libtinfo6.deb
ADD --checksum=sha256:9dc79782a4b0c54a87d0966fc562734c0909914fa346d8259ebb8affbc1c81dd https://snapshot.ubuntu.com/ubuntu/20261223T000000Z/pool/main/t/tar/tar_1.34+dfsg-1ubuntu0.1.22.04.7_amd64.deb /tmp/tar.deb

# The installer only needs the official mongod bootstrap, local mongosh and
# cold tar backups. Build an independent filesystem without package managers,
# PAM/login utilities, database tools, routers or compilers.
RUN <<'BUILD'
#!/bin/bash
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
dpkg -i /tmp/*.deb
test "$(dpkg --print-architecture)" = amd64

root=/runtime
mkdir -p "$root"/{usr/local/bin,usr/bin,etc/ssl/certs,var/lib/dpkg,docker-entrypoint-initdb.d}
install -d -m 1777 "$root/tmp"
install -d -o mongodb -g mongodb "$root"/data/{configdb,db}
cp -a --parents /etc/{passwd,group,nsswitch.conf,os-release} /usr/lib/os-release \
    /usr/share/zoneinfo /etc/ssl/certs/ca-certificates.crt "$root"
ln -s usr/bin "$root/bin"
ln -s bash "$root/usr/bin/sh"

# Specialize the pinned upstream script to amd64. Bash can check whether
# the child still exists without shipping ps and its service-manager stack.
entry="$root/usr/local/bin/docker-entrypoint.sh"
sed -e 's/exec gosu mongodb /exec setpriv --reuid=mongodb --regid=mongodb --init-groups -- /' \
    -e 's/^dpkgArch=.*$/dpkgArch=amd64/' \
    -e 's/&& ps "/\&\& kill -0 -- "/' /usr/local/bin/docker-entrypoint.sh > "$entry"
chmod 755 "$entry"
grep -q 'exec setpriv --reuid=mongodb' "$entry"
grep -q '^dpkgArch=amd64$' "$entry"
grep -q 'kill -0 -- ' "$entry"

# Include libraries loaded by name as well as the dynamic linker's closure.
files=(/usr/bin/{bash,cat,chown,env,find,grep,gzip,id,jq,mongod,mongosh,numactl,rm,setpriv,sleep,stat,tar,true}
       /usr/lib/mongosh_crypt_v1.so /lib/x86_64-linux-gnu/libnss_{dns,files}.so.2)
ldd "${files[@]}" > /tmp/linked
if grep 'not found' /tmp/linked; then exit 1; fi
awk '$2 == "=>" && $3 ~ /^\// {print $3} $1 ~ /^\// && $2 ~ /^\(/ {print $1}' /tmp/linked > /tmp/files
printf '%s\n' "${files[@]}" >> /tmp/files

# Resolve the package owning every binary, including symlinks on merged /usr.
# Fail the build on an unknown owner. Keep its exact installed version and
# copyright notices in the final image for offline scans and SBOM generation.
printf '%s\n' base-files base-passwd tzdata ca-certificates > /tmp/packages
while read -r path; do
    real=$(readlink -f "$path")
    owner=$(dpkg-query -S "$real" 2>/dev/null || dpkg-query -S "${real#/usr}")
    echo "${owner%%:*}" >> /tmp/packages
    install -D "$real" "$root$path"
done < <(sort -u /tmp/files)
mapfile -t packages < <(sort -u /tmp/packages)
dpkg-query -s "${packages[@]}" > "$root/var/lib/dpkg/status"
for pkg in "${packages[@]}"; do
    doc="/usr/share/doc/$pkg/copyright"
    if test -f "$doc"; then install -D -m 644 "$doc" "$root$doc"; fi
done
cp -a --parents /usr/share/common-licenses "$root"
BUILD

FROM scratch
COPY --from=catalog /runtime/ /
ENV HOME=/data/db MONGO_MAJOR=7.0 MONGO_VERSION=7.0.50
VOLUME ["/data/configdb", "/data/db"]
ENTRYPOINT ["docker-entrypoint.sh"]
CMD ["mongod"]
