#!/bin/sh
set -eu

SFTP_USER="${SFTP_USER:-syncuser}"
SFTP_PASS="${SFTP_PASS:-changeme}"
SFTP_UID="${SFTP_UID:-1001}"
SFTP_GID="${SFTP_GID:-1001}"

# Generate SSH host keys if missing
if [ ! -f /etc/ssh/ssh_host_ed25519_key ] || [ ! -f /etc/ssh/ssh_host_rsa_key ]; then
    ssh-keygen -A
fi

# Create group and user if not present
if ! getent group "${SFTP_USER}" >/dev/null 2>&1; then
    addgroup -g "${SFTP_GID}" "${SFTP_USER}"
fi

if ! id -u "${SFTP_USER}" >/dev/null 2>&1; then
    adduser -D -u "${SFTP_UID}" -G "${SFTP_USER}" -h "/home/${SFTP_USER}" -s /sbin/nologin "${SFTP_USER}"
fi

# Set SFTP user password (also unlocks account created with adduser -D)
printf '%s:%s\n' "${SFTP_USER}" "${SFTP_PASS}" | chpasswd

# Chroot directory MUST be owned by root:root and not writable by others
mkdir -p "/home/${SFTP_USER}/storage"
chown root:root "/home/${SFTP_USER}"
chmod 755 "/home/${SFTP_USER}"

# Writable storage mount inside chroot (/storage from SFTP client perspective)
chown "${SFTP_UID}:${SFTP_GID}" "/home/${SFTP_USER}/storage"
chmod 755 "/home/${SFTP_USER}/storage"

exec /usr/sbin/sshd -D -e
