FROM alpine:3.20

RUN apk add --no-cache openssh-server openssh-sftp-server shadow

RUN mkdir -p /var/run/sshd

COPY sshd_config /etc/ssh/sshd_config
COPY entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

EXPOSE 22

ENTRYPOINT ["/entrypoint.sh"]
