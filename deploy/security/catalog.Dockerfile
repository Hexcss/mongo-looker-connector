# MongoDB 7.0.50 for the standalone Linux/amd64 catalog. Build with no context.
FROM mongo:7@sha256:1a9a2788f42f574f0f937c9c0c981fe84140a2b6bcb2777d9edcb7896ef19b97 AS catalog

# Ubuntu Jammy security updates, pinned independently of the moving archive.
ADD --checksum=sha256:9ee418dd0a499842f5b59f9698c49ed7a94e2e10b0ca6110563a6ab7a0f9e44a https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/g/glibc/libc6_2.35-0ubuntu3.19_amd64.deb /tmp/libc6.deb
ADD --checksum=sha256:5b5178221c28a21b9b9a5e7e2c0f47b09c616bd7a66890a472397e2c6e1586b5 https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/g/glibc/libc-bin_2.35-0ubuntu3.19_amd64.deb /tmp/libc-bin.deb
ADD --checksum=sha256:fc103a4f6b6042ae7d66947af05d987d14f4535c5ea7da3e7d5e9c6345928669 https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/g/gcc-12/gcc-12-base_12.3.0-1ubuntu1~22.04.4_amd64.deb /tmp/gcc-12-base.deb
ADD --checksum=sha256:623ac982d7dbac4c0bcb6406d1485fd50e3218aaf551bc23bf7f17a7b903ccbd https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/j/jq/jq_1.6-2.1ubuntu3.4_amd64.deb /tmp/jq.deb
ADD --checksum=sha256:23e674042c3d4f918756499ace5cb6bed6a17bf829cf7c0cad7491389429941d https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/g/gcc-12/libgcc-s1_12.3.0-1ubuntu1~22.04.4_amd64.deb /tmp/libgcc-s1.deb
ADD --checksum=sha256:bfcd3356ca48aa77d4f745deea062f5753f308263849682a299da3a95f0e9c9d https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/k/krb5/libgssapi-krb5-2_1.19.2-2ubuntu0.12_amd64.deb /tmp/libgssapi-krb5-2.deb
ADD --checksum=sha256:590ee37e9b8f9badf801c8e33b102d0101d509ce47a74df14befe52024dbdb07 https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/j/jq/libjq1_1.6-2.1ubuntu3.4_amd64.deb /tmp/libjq1.deb
ADD --checksum=sha256:3f2191793d49f487b19e2f698acd452f2809e1aef5e8c40edb866587121f37fd https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/k/krb5/libk5crypto3_1.19.2-2ubuntu0.12_amd64.deb /tmp/libk5crypto3.deb
ADD --checksum=sha256:f073bb0fed7db5552362721097b652eb8a565fe9acdcc55518cb94cef291e5c5 https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/k/krb5/libkrb5-3_1.19.2-2ubuntu0.12_amd64.deb /tmp/libkrb5-3.deb
ADD --checksum=sha256:e2619014470ba5ec97a910e509b1ed2b18f05cf96d1e5a974f5c4b6f9a1d7b99 https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/k/krb5/libkrb5support0_1.19.2-2ubuntu0.12_amd64.deb /tmp/libkrb5support0.deb
ADD --checksum=sha256:fadf50ce81b1135f6864183afe1aa6da616b816fde3912265a12fa63cda32f3a https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/n/ncurses/libncurses6_6.3-2ubuntu0.4_amd64.deb /tmp/libncurses6.deb
ADD --checksum=sha256:ebc7d404f5b2c36309b7e1d717a4f75c901fdc566c2ac676511c390d5ee7fc38 https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/n/ncurses/libncursesw6_6.3-2ubuntu0.4_amd64.deb /tmp/libncursesw6.deb
ADD --checksum=sha256:b8ace115e360edf9e1da646a5a3c8f5fa8f721b9db613081a81634039b7a868e https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/o/openssl/libssl3_3.0.2-0ubuntu1.31_amd64.deb /tmp/libssl3.deb
ADD --checksum=sha256:3adcb21e6514b92ba94c3b02b2df76b533e8341e2b967b4b7c195784bbac934a https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/g/gcc-12/libstdc++6_12.3.0-1ubuntu1~22.04.4_amd64.deb /tmp/libstdc++6.deb
ADD --checksum=sha256:6f838f7a505210f1e7dfb779714aecbed5e14a1855aebe3e10ad8ed3077f883d https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/n/ncurses/libtinfo6_6.3-2ubuntu0.4_amd64.deb /tmp/libtinfo6.deb
ADD --checksum=sha256:9dc79782a4b0c54a87d0966fc562734c0909914fa346d8259ebb8affbc1c81dd https://snapshot.ubuntu.com/ubuntu/20261214T000000Z/pool/main/t/tar/tar_1.34+dfsg-1ubuntu0.1.22.04.7_amd64.deb /tmp/tar.deb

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
