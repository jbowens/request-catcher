#!/bin/sh
# Install in /etc/letsencrypt/renewal-hooks/deploy/. Certbot runs it after each
# successful renewal. The server only loads its certificate at startup, so
# restart it. Open tabs reconnect on their own.
systemctl try-restart requestcatcher.service
