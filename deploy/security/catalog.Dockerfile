# MongoDB 7.0.50 for the standalone Linux/amd64 catalog. Build with no context.
FROM mongo:7@sha256:1a9a2788f42f574f0f937c9c0c981fe84140a2b6bcb2777d9edcb7896ef19b97 AS catalog

# Ubuntu Jammy security updates, pinned independently of the moving archive.
ADD --checksum=sha256:9ee418dd0a499842f5b59f9698c49ed7a94e2e10b0ca6110563a6ab7a0f9e44a https://snapshot.ubuntu.com/ubuntu/20261213T000000Z/pool/main/g/glibc/libc6_2.35-0ubuntu3.19_amd64.deb /tmp/libc6.deb
ADD --checksum=sha256:5b5178221c28a21b9b9a5e7e2c0f47b09c616bd7a66890a472397e2c6e1586b5 https://snapshot.ubuntu.com/ubuntu/20261213T000000Z/pool/main/g/glibc/libc-bin_2.35-0ubuntu3.19_amd64.deb /tmp/libc-bin.deb

# The catalog uses mongod, mongosh and cold backups via tar. It never uses a
# custom YAML config, mongos or the database tools. Keep the upstream init flow
# and drop privileges with Ubuntu's setpriv instead of a separate Go binary.
RUN set -eu; \
    DEBIAN_FRONTEND=noninteractive dpkg -i /tmp/libc6.deb /tmp/libc-bin.deb; \
    dpkg --purge mongodb-org mongodb-org-tools mongodb-org-database mongodb-org-mongos mongodb-org-database-tools-extra mongodb-database-tools; \
    rm /tmp/libc6.deb /tmp/libc-bin.deb /js-yaml.js /usr/local/bin/gosu; \
    rm -r /opt/js-yaml; \
    sed -i 's/exec gosu mongodb /exec setpriv --reuid=mongodb --regid=mongodb --init-groups -- /' /usr/local/bin/docker-entrypoint.sh; \
    grep -q 'exec setpriv --reuid=mongodb' /usr/local/bin/docker-entrypoint.sh; \
    setpriv --reuid=mongodb --regid=mongodb --init-groups -- mongod --version; \
    mongosh --version; \
    tar --version

# Copy the resulting filesystem so removed packages are absent from every
# layer of the runtime image. Preserve package metadata for the image scan.
FROM scratch
COPY --from=catalog / /
ENV HOME=/data/db MONGO_MAJOR=7.0 MONGO_VERSION=7.0.50
VOLUME ["/data/configdb", "/data/db"]
ENTRYPOINT ["docker-entrypoint.sh"]
CMD ["mongod"]
