#!/bin/sh

# Start fail2ban with the pw-ipl jail
if [ "$XUI_ENABLE_FAIL2BAN" = "true" ]; then
    LOG_FOLDER="${XUI_LOG_FOLDER:-/var/log/pw-panel}"
    mkdir -p "$LOG_FOLDER"
    touch "$LOG_FOLDER/pwipl.log" "$LOG_FOLDER/pwipl-banned.log"

    mkdir -p /etc/fail2ban/jail.d /etc/fail2ban/filter.d /etc/fail2ban/action.d

    cat > /etc/fail2ban/jail.d/pw-ipl.conf << EOF
[pw-ipl]
enabled=true
backend=auto
filter=pw-ipl
action=pw-ipl
logpath=$LOG_FOLDER/pwipl.log
maxretry=1
findtime=32
bantime=30m
EOF

    cat > /etc/fail2ban/filter.d/pw-ipl.conf << 'EOF'
[Definition]
datepattern = ^%%Y/%%m/%%d %%H:%%M:%%S
failregex   = \[LIMIT_IP\]\s*Email\s*=\s*<F-USER>.+</F-USER>\s*\|\|\s*Disconnecting OLD IP\s*=\s*<ADDR>\s*\|\|\s*Timestamp\s*=\s*\d+
ignoreregex =
EOF

    # Ports to exempt from the ban so an over-limit proxy client can never lock
    # the administrator out of SSH or the panel. The ban still covers every other
    # TCP port (including all Xray inbounds), so IP-limit keeps working for inbounds
    # added later without regenerating these files.
    SSH_PORTS=$(grep -oE '^[[:space:]]*Port[[:space:]]+[0-9]+' /etc/ssh/sshd_config 2>/dev/null | grep -oE '[0-9]+' | paste -sd, -)
    [ -z "$SSH_PORTS" ] && SSH_PORTS="22"
    PANEL_PORT=$(/app/pw-panel setting -show true 2>/dev/null | grep -Eo 'port: .+' | awk '{print $2}')
    EXEMPT_PORTS="$SSH_PORTS"
    [ -n "$PANEL_PORT" ] && EXEMPT_PORTS="$EXEMPT_PORTS,$PANEL_PORT"

    cat > /etc/fail2ban/action.d/pw-ipl.conf << EOF
[INCLUDES]
before = iptables-allports.conf

[Definition]
actionstart = <iptables> -N f2b-<name>
              <iptables> -A f2b-<name> -j <returntype>
              <iptables> -I <chain> -j f2b-<name>

actionstop = <iptables> -D <chain> -j f2b-<name>
             <actionflush>
             <iptables> -X f2b-<name>

actioncheck = <iptables> -n -L <chain> | grep -q 'f2b-<name>[ \t]'

actionban = <iptables> -I f2b-<name> 1 -s <ip> -p tcp -m multiport ! --dports <exemptports> -j <blocktype>
            <iptables> -I f2b-<name> 1 -s <ip> -p udp -m multiport ! --dports <exemptports> -j <blocktype>
            echo "\$(date +"%%Y/%%m/%%d %%H:%%M:%%S")   BAN   [Email] = <F-USER> [IP] = <ip> banned for <bantime> seconds." >> $LOG_FOLDER/pwipl-banned.log

actionunban = <iptables> -D f2b-<name> -s <ip> -p tcp -m multiport ! --dports <exemptports> -j <blocktype>
              <iptables> -D f2b-<name> -s <ip> -p udp -m multiport ! --dports <exemptports> -j <blocktype>
              echo "\$(date +"%%Y/%%m/%%d %%H:%%M:%%S")   UNBAN   [Email] = <F-USER> [IP] = <ip> unbanned." >> $LOG_FOLDER/pwipl-banned.log

[Init]
name = default
chain = INPUT
exemptports = $EXEMPT_PORTS
EOF

    fail2ban-client -x start
fi

# Certificate auto-renewal: acme.sh (installed by the panel's SSL menu) relies
# on a root crontab entry, but the crontab is lost when the container is
# recreated and crond was never started. Re-register the job and run crond so
# renewals actually fire; mount /root/.acme.sh as a volume to keep acme state.
if [ -f /root/.acme.sh/acme.sh ]; then
    /root/.acme.sh/acme.sh --install-cronjob >/dev/null 2>&1
    crond
fi

# Default local node (fresh installs): the image carries the
# pw-panel-node agent (DockerInit.sh). Its home lives inside the DB
# volume so the node's identity (cert + token hash) survives container
# recreation together with the database that holds its panel record.
# On a truly fresh volume (no database yet) the agent is installed
# with a loopback bind and an enrolment file is left for the panel's
# first start — the same hand-off install.sh performs (see
# internal/web/service/local_node.go). An existing database is never
# enrolled from here. Failures only cost the local node, never the
# panel: everything is best-effort.
NODE_HOME="/etc/pw-panel/node-agent"
if [ -x /app/pw-panel-node ]; then
    mkdir -p "$NODE_HOME/bin"
    for f in /app/bin/xray-linux-* /app/bin/geoip.dat /app/bin/geosite.dat /app/bin/geoip_IR.dat /app/bin/geosite_IR.dat /app/bin/geoip_RU.dat /app/bin/geosite_RU.dat; do
        [ -e "$f" ] && ln -sf "$f" "$NODE_HOME/bin/$(basename "$f")"
    done
    [ -f "$NODE_HOME/bin/speedlimits.json" ] || printf '%s\n' '{"users": []}' > "$NODE_HOME/bin/speedlimits.json"
    if [ ! -f "$NODE_HOME/node.json" ] && [ ! -f /etc/pw-panel/pw-panel.db ] && [ ! -f /etc/pw-panel/local-node.json ]; then
        SUMMARY=$(PWPANEL_NODE_HOME="$NODE_HOME" /app/pw-panel-node install --port 23889 --host 127.0.0.1 --bind 127.0.0.1 2> /dev/null)
        TOKEN=$(printf '%s\n' "$SUMMARY" | sed -n 's/^Token: //p')
        FP=$(printf '%s\n' "$SUMMARY" | sed -n 's/^Cert-Fingerprint: //p')
        if [ ${#TOKEN} -eq 64 ] && [ ${#FP} -eq 64 ]; then
            printf '{\n  "name": "لوکال",\n  "host": "127.0.0.1",\n  "port": 23889,\n  "token": "%s",\n  "certFingerprint": "%s"\n}\n' "$TOKEN" "$FP" > /etc/pw-panel/local-node.json.tmp
            chmod 600 /etc/pw-panel/local-node.json.tmp
            mv /etc/pw-panel/local-node.json.tmp /etc/pw-panel/local-node.json
            echo "DockerEntrypoint: local node agent installed on 127.0.0.1:23889; the panel will register it as «لوکال» on first start"
        else
            echo "DockerEntrypoint: local node summary unparsable; skipping enrolment"
        fi
    fi
    if [ -f "$NODE_HOME/node.json" ]; then
        PWPANEL_NODE_HOME="$NODE_HOME" nohup /app/pw-panel-node serve > "$NODE_HOME/agent.log" 2>&1 &
    fi
fi

# Run pw-panel
exec /app/pw-panel
