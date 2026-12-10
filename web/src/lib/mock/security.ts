// Mock de Seguridad (/api/security/...) y de los topics security.summary y security.findings.
// Las formas siguen a internal/security (ver lib/types.ts). Todo inventado: IPs de
// documentación (192.0.2.x), hosts genéricos (server, hub, pc-main) y example.ts.net.
import type { Field, SecCategory, SecSeverity, SecState, SecurityCheck, SecurityFinding, SecurityFindingsEvent, SecuritySummary, SettingsDoc } from "../types";

const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;
const t0 = Date.now();

export const securitySettingsSection = {
  id: "security",
  title: "Seguridad",
  help: "Chequeos de seguridad de solo lectura sobre el server, los agentes, Docker, la red, Tailscale y Home Assistant.",
  fields: [
    {
      key: "security.every",
      label: "Cada cuánto escanear",
      type: "duration",
      unit: "s",
      default: 21600,
      min: 900,
      max: 604800,
      help: "Cada cuánto corren todos los chequeos en el server y se les pide el informe de seguridad a los agentes (lo mandan en su próximo envío). También corren al arrancar y con \"Escanear ahora\". Ninguno cambia nada: leen archivos y corren comandos que solo miran (ss, apt list, sshd -T...). Más corto es más al día a cambio de unos segundos de trabajo en cada host. El cambio vale desde el próximo escaneo.",
    },
    {
      key: "security.image_max_age_days",
      label: "Antigüedad máxima de una imagen",
      type: "number",
      unit: "días",
      default: 90,
      min: 7,
      max: 3650,
      help: "Un container que usa una imagen :latest (o sin tag) más vieja que esto se marca como info (y como warn si tiene más del cuádruple): con :latest la idea es seguir las versiones nuevas. La fecha es la de la imagen local, de la API de Docker. El cambio vale desde el próximo escaneo.",
    },
    {
      key: "security.new_device_days",
      label: "Device nuevo durante",
      type: "number",
      unit: "días",
      default: 7,
      min: 1,
      max: 90,
      help: "Cuántos días un device que apareció en la red (según Red) figura como \"Device nuevo\". No cuentan los que ya estaban en el primer inventario ni los que tienen un nombre puesto en Red. El cambio vale desde el próximo escaneo.",
    },
    {
      key: "security.key_expiry_days",
      label: "Avisar vencimiento de llaves de Tailscale",
      type: "number",
      unit: "días",
      default: 14,
      min: 1,
      max: 90,
      help: "Con cuántos días de anticipación se marca que la llave de un nodo del tailnet vence (sale de tailscale status --json en el server). Un nodo con la llave vencida no se conecta hasta que alguien vuelve a iniciar sesión. El cambio vale desde el próximo escaneo.",
    },
    {
      key: "security.history_days",
      label: "Días de historial resuelto",
      type: "number",
      unit: "días",
      default: 90,
      min: 7,
      max: 3650,
      help: "Cuántos días se guardan los hallazgos resueltos (para ver qué se arregló y cuándo). Los open y los accepted no se borran. Bajarlo borra los viejos en la próxima limpieza (una vez por hora).",
    },
  ] as Field[],
};

// ---------- hallazgos ----------

let seq = 0;
const mk = (
  o: Pick<SecurityFinding, "check" | "category" | "host" | "severity" | "title" | "detail" | "fix"> & Partial<SecurityFinding>,
): SecurityFinding => ({
  id: `f${String(++seq).padStart(2, "0")}${o.check.replace(/[^a-z]/g, "").slice(0, 6)}`,
  resource: "",
  first_seen: t0 - 9 * DAY,
  last_seen: t0 - 12 * MIN,
  state: "open",
  ...o,
});

const findings: SecurityFinding[] = [
  // server
  mk({
    check: "ssh",
    category: "server",
    host: "server",
    resource: "tcp/22",
    severity: "warn",
    title: "SSH acepta contraseñas",
    detail: "sshd tiene PasswordAuthentication yes: cualquiera que llegue al puerto 22 puede probar contraseñas. En la LAN y por Tailscale alcanza con las llaves.",
    fix: "Dejá entrar solo con llave. Antes de recargar, probá desde otra terminal que tu llave entra, así no te quedás afuera.",
    command: "sudo sed -i 's/^#\\?PasswordAuthentication.*/PasswordAuthentication no/' /etc/ssh/sshd_config && sudo systemctl reload ssh",
    link: "#/hosts/server",
    first_seen: t0 - 34 * DAY,
  }),
  mk({
    check: "ssh",
    category: "server",
    host: "hub",
    resource: "tcp/22",
    severity: "info",
    title: "SSH permite entrar como root con llave",
    detail: "PermitRootLogin está en prohibit-password: root puede entrar con una llave. Es más seguro entrar con un usuario y usar sudo.",
    fix: "Poné PermitRootLogin no y recargá sshd.",
    command: "sudo sed -i 's/^#\\?PermitRootLogin.*/PermitRootLogin no/' /etc/ssh/sshd_config && sudo systemctl reload ssh",
    link: "#/hosts/hub",
    first_seen: t0 - 20 * DAY,
  }),
  mk({
    check: "unattended",
    category: "server",
    host: "server",
    severity: "info",
    title: "unattended-upgrades apagado",
    detail: "Los parches de seguridad de Debian no se instalan solos: hay que correr apt upgrade a mano.",
    fix: "Instalá y activá unattended-upgrades, que instala solo los parches de seguridad.",
    command: "sudo apt install unattended-upgrades\nsudo dpkg-reconfigure -plow unattended-upgrades",
    link: "#/hosts/server",
    first_seen: t0 - 60 * DAY,
    state: "accepted",
    accepted_at: t0 - 40 * DAY,
    accepted_reason: "Actualizo a mano los domingos, después de leer el changelog.",
  }),
  mk({
    check: "firewall",
    category: "server",
    host: "hub",
    severity: "info",
    title: "Sin firewall activo",
    detail: "ufw está instalado pero inactivo y nftables no tiene reglas.",
    fix: "Activá ufw dejando pasar SSH.",
    command: "sudo ufw allow OpenSSH && sudo ufw enable",
    link: "#/hosts/hub",
    first_seen: t0 - 15 * DAY,
    last_seen: t0 - 3 * DAY,
    state: "resolved",
    resolved_at: t0 - 3 * DAY,
  }),
  // docker
  mk({
    check: "docker_root",
    category: "docker",
    host: "server",
    severity: "info",
    title: "12 containers corren como root",
    detail: "No tienen user: en el compose ni USER en la imagen, así que el proceso adentro es root. Si alguien rompe la app, tiene root adentro del container (y más fácil de escaparse).",
    fix: "En los que se pueda, poné user: \"1000:1000\" en el compose (muchas imágenes de linuxserver aceptan PUID y PGID).",
    link: "#/apps",
    first_seen: t0 - 30 * DAY,
  }),
  mk({
    check: "docker_ports",
    category: "docker",
    host: "server",
    resource: "postgres",
    severity: "warn",
    title: "Postgres publicado en 0.0.0.0:5432",
    detail: "El container postgres publica el 5432 en todas las interfaces: cualquier device de la LAN puede intentar conectarse. Docker se saltea ufw al publicar puertos.",
    fix: "Si solo lo usan otros containers, sacá el ports: (se hablan por la red de Docker). Si lo necesitás desde el server, publicalo en 127.0.0.1.",
    command: '# en el compose de postgres\nports:\n  - "127.0.0.1:5432:5432"',
    link: "#/apps",
    first_seen: t0 - 12 * DAY,
    last_seen: t0 - 2 * DAY,
    state: "resolved",
    resolved_at: t0 - 2 * DAY,
  }),
  mk({
    check: "docker_sock",
    category: "docker",
    host: "server",
    resource: "portainer",
    severity: "warn",
    title: "Container con docker.sock sin socket-proxy",
    detail: "portainer monta /var/run/docker.sock: quien controle ese container controla Docker entero, y con eso el server.",
    fix: "Poné un socket-proxy que deje pasar solo lo que hace falta y apuntá el container a él (DOCKER_HOST=tcp://socket-proxy:2375).",
    command: "# en el compose\nsocket-proxy:\n  image: tecnativa/docker-socket-proxy\n  environment:\n    CONTAINERS: 1\n  volumes:\n    - /var/run/docker.sock:/var/run/docker.sock:ro",
    link: "#/apps",
    first_seen: t0 - 50 * DAY,
    state: "accepted",
    accepted_at: t0 - 21 * DAY,
    accepted_reason: "Portainer lo necesita entero y solo se entra por Tailscale.",
  }),
  mk({
    check: "docker_privileged",
    category: "docker",
    host: "server",
    resource: "homeassistant",
    severity: "warn",
    title: "Container privileged: homeassistant",
    detail: "Corre con privileged: true: tiene acceso a todos los dispositivos del server y puede salirse del container.",
    fix: "Pasale solo los dispositivos que usa (devices: - /dev/ttyUSB0) en vez de privileged.",
    link: "#/apps",
    first_seen: t0 - 50 * DAY,
    state: "accepted",
    accepted_at: t0 - 21 * DAY,
    accepted_reason: "Lo necesita para el Bluetooth y el dongle Zigbee.",
  }),
  // red
  mk({
    check: "lan_ports",
    category: "net",
    host: "192.0.2.40",
    resource: "tcp/23",
    severity: "crit",
    title: "Telnet abierto en 192.0.2.40",
    detail: "El device 192.0.2.40 (fabricante: Hikvision) tiene telnet abierto. Telnet manda la clave sin cifrar y muchas cámaras traen una clave de fábrica conocida.",
    fix: "Apagá telnet en la configuración del device. Si no se puede, bloquealo en el router o pasá el device a una red aparte sin salida a internet.",
    link: "#/red",
    first_seen: t0 - 2 * DAY,
  }),
  mk({
    check: "new_device",
    category: "net",
    host: "192.0.2.77",
    severity: "info",
    title: "Device nuevo en la red: 192.0.2.77",
    detail: "Apareció hace 3 días (fabricante: Espressif, suele ser un enchufe o un sensor Wi-Fi). Si no lo reconocés, revisalo.",
    fix: "Ponele nombre en Red → Devices si es tuyo; si no, bloquealo en el router.",
    link: "#/red/dispositivos",
    first_seen: t0 - 3 * DAY,
  }),
  // tailscale
  mk({
    check: "ts_funnel",
    category: "tailscale",
    host: "server",
    resource: "https:443",
    severity: "crit",
    title: "Funnel prendido",
    detail: "tailscale funnel publica el puerto 8080 de server en internet, en https://server.example.ts.net. Cualquiera con el link llega a esa app sin estar en el tailnet.",
    fix: "Si no lo usás, apagalo. Si lo necesitás, que la app de atrás tenga login.",
    command: "sudo tailscale funnel reset",
    link: "#/red",
    first_seen: t0 - 16 * DAY,
    state: "accepted",
    accepted_at: t0 - 15 * DAY,
    accepted_reason: "Es el calendario compartido, que tiene login propio.",
  }),
  mk({
    check: "ts_key_expiry",
    category: "tailscale",
    host: "hub",
    severity: "warn",
    title: "Llave de Tailscale de hub vence en 9 días",
    detail: "Cuando venza, hub sale del tailnet hasta que alguien vuelva a loguearlo, y Sentinel deja de recibir sus datos.",
    fix: "Volvé a loguearlo antes de que venza, o desactivá el vencimiento de la llave de hub en la consola de Tailscale (Machines → … → Disable key expiry).",
    command: "sudo tailscale up --force-reauth",
    link: "#/hosts/hub",
    first_seen: t0 - 5 * DAY,
  }),
  // home
  mk({
    check: "ha_update",
    category: "home",
    host: "home-assistant",
    severity: "warn",
    title: "Update disponible: Home Assistant Core 2026.11.3 → 2026.12.0",
    detail: "La versión instalada es 2026.11.3. Las versiones nuevas traen arreglos de seguridad; la 2026.12.0 salió hace 6 días.",
    fix: "Leé las breaking changes de la versión y actualizá desde Settings → System → Updates en Home Assistant (o con docker compose pull si corre en Docker).",
    command: "docker compose pull homeassistant && docker compose up -d homeassistant",
    link: "#/hogar",
    first_seen: t0 - 6 * DAY,
  }),
  // sentinel
  mk({
    check: "sentinel_listen",
    category: "sentinel",
    host: "sentinel",
    resource: "tcp/8080",
    severity: "warn",
    title: "Sentinel escucha en 0.0.0.0 sin login",
    detail: "La UI y la API de Sentinel contestan en todas las interfaces y no piden login: cualquiera de la LAN ve todo y puede cambiar settings.",
    fix: "Escuchá solo en 127.0.0.1 y en la IP de Tailscale (Settings → General → Dirección).",
    link: "#/settings/core",
    first_seen: t0 - 40 * DAY,
    last_seen: t0 - 6 * DAY,
    state: "resolved",
    resolved_at: t0 - 6 * DAY,
  }),
  mk({
    check: "sentinel_https",
    category: "sentinel",
    host: "sentinel",
    severity: "info",
    title: "Sentinel sin HTTPS",
    detail: "Se entra por http://. Por Tailscale el tráfico ya va cifrado, pero en la LAN no.",
    fix: "Publicalo con tailscale serve para tener HTTPS con certificado válido.",
    command: "sudo tailscale serve --bg 8080",
    link: "#/settings/core",
    first_seen: t0 - 40 * DAY,
  }),
  // agentes
  mk({
    check: "agent_report",
    category: "agents",
    host: "pc-main",
    severity: "info",
    title: "El agente de pc-main no informa seguridad: actualizalo",
    detail: "pc-main tiene el agente 1.0.4, que no sabe mandar el informe de seguridad (sshd, firewall, updates). Los checks de ese host quedan en Skip.",
    fix: "Instalá la última versión del agente en pc-main (Settings → Hosts → pc-main → Instalar).",
    link: "#/hosts/pc-main",
    first_seen: t0 - 8 * DAY,
  }),
];

// ---------- checks ----------

type CheckDef = Omit<SecurityCheck, "open" | "ran_at"> & { ran_at?: number };
const checks: CheckDef[] = [
  { id: "ssh", category: "server", host: "server", title: "SSH (sshd)", source: "sshd -T o /etc/ssh/sshd_config + sshd_config.d", result: "warn" },
  { id: "ssh", category: "server", host: "hub", title: "SSH (sshd)", source: "informe del agente: sshd -T", result: "info" },
  { id: "ssh", category: "server", host: "pc-main", title: "SSH (sshd)", source: "informe del agente", result: "skip", note: "el agente de pc-main no manda el informe" },
  { id: "firewall", category: "server", host: "server", title: "Firewall", source: "nft list ruleset, ufw status", result: "ok", note: "nftables: 14 reglas" },
  { id: "firewall", category: "server", host: "hub", title: "Firewall", source: "informe del agente: ufw status", result: "ok", note: "ufw activo" },
  { id: "updates", category: "server", host: "server", title: "Updates de seguridad", source: "apt list --upgradable (sin apt update)", result: "ok", note: "0 pendientes" },
  { id: "updates", category: "server", host: "hub", title: "Updates de seguridad", source: "informe del agente: apt list --upgradable", result: "ok", note: "0 pendientes" },
  { id: "unattended", category: "server", host: "server", title: "unattended-upgrades", source: "/etc/apt/apt.conf.d/20auto-upgrades", result: "info", note: "1 accepted" },
  { id: "empty_passwords", category: "server", host: "hub", title: "Usuarios sin contraseña", source: "/etc/shadow", result: "skip", note: "el agente no corre como root: sin /etc/shadow" },
  { id: "empty_passwords", category: "server", host: "server", title: "Usuarios sin contraseña", source: "/etc/shadow", result: "ok" },
  { id: "docker_ports", category: "docker", host: "server", title: "Puertos publicados", source: "docker ps: Ports", result: "ok", note: "todos en 127.0.0.1 o la IP de Tailscale" },
  { id: "docker_sock", category: "docker", host: "server", title: "docker.sock montado", source: "docker inspect: Mounts", result: "warn", note: "1 accepted" },
  { id: "docker_privileged", category: "docker", host: "server", title: "Containers privileged", source: "docker inspect: HostConfig.Privileged", result: "warn", note: "1 accepted" },
  { id: "docker_root", category: "docker", host: "server", title: "Containers como root", source: "docker inspect: Config.User", result: "info" },
  { id: "image_age", category: "docker", host: "server", title: "Imágenes viejas", source: "docker image inspect: Created", result: "ok", note: "la más vieja tiene 41 días" },
  { id: "image_cves", category: "docker", host: "server", title: "CVEs en imágenes", source: "trivy image --severity HIGH,CRITICAL", result: "skip", note: "solo corre con Buscar CVEs" },
  { id: "lan_ports", category: "net", host: "lan", title: "Puertos peligrosos en la LAN", source: "puertos ya vistos por Red; nmap -F con Port scan de la LAN", result: "crit", note: "telnet, smb, rdp, vnc y bases de datos" },
  { id: "new_device", category: "net", host: "lan", title: "Devices nuevos", source: "inventario de Red", result: "info" },
  { id: "upnp", category: "net", host: "192.0.2.1", title: "UPnP en el router", source: "SSDP (M-SEARCH a 239.255.255.250)", result: "error", note: "el router no contestó en 3 s" },
  { id: "ts_funnel", category: "tailscale", host: "server", title: "Funnel", source: "tailscale funnel status --json", result: "crit", note: "1 accepted" },
  { id: "ts_key_expiry", category: "tailscale", host: "hub", title: "Vencimiento de la llave", source: "tailscale status --json: KeyExpiry", result: "warn" },
  { id: "ts_key_expiry", category: "tailscale", host: "server", title: "Vencimiento de la llave", source: "tailscale status --json: KeyExpiry", result: "ok", note: "vencimiento desactivado" },
  { id: "ts_acl", category: "tailscale", host: "tailnet", title: "ACL del tailnet", source: "API de Tailscale", result: "skip", note: "hace falta una API key de Tailscale para leer la ACL" },
  { id: "ha_update", category: "home", host: "home-assistant", title: "Versión de Home Assistant", source: "API de Home Assistant: update.home_assistant_core_update", result: "warn", note: "versión 2026.11.3" },
  { id: "ha_admins", category: "home", host: "home-assistant", title: "Usuarios admin", source: "API de Home Assistant: config/auth/list", result: "ok", note: "1 admin" },
  { id: "sentinel_listen", category: "sentinel", host: "sentinel", title: "Dirección y login", source: "core.listen", result: "ok", note: "127.0.0.1 y Tailscale" },
  { id: "sentinel_https", category: "sentinel", host: "sentinel", title: "HTTPS", source: "core.listen, tailscale serve status", result: "info" },
  { id: "sentinel_files", category: "sentinel", host: "sentinel", title: "Permisos de los datos", source: "stat de sentinel.db y secrets.json", result: "ok", note: "0600, dueño sentinel" },
  { id: "agent_report", category: "agents", host: "hub", title: "Informe de seguridad", source: "agente", result: "ok", note: "agente 1.1.2" },
  { id: "agent_report", category: "agents", host: "pc-main", title: "Informe de seguridad", source: "agente", result: "info", note: "agente 1.0.4" },
  { id: "agent_report", category: "agents", host: "notebook", title: "Informe de seguridad", source: "agente", result: "error", note: "offline hace 3 h: no mandó el informe" },
];

// ---------- estado ----------

const rank: Record<SecSeverity, number> = { ok: 0, info: 1, warn: 2, crit: 3 };
const st = {
  lastScan: { started: t0 - 12 * MIN - 3400, ended: t0 - 12 * MIN, took_ms: 3400, trigger: "timer" } as SecuritySummary["last_scan"],
  running: false,
  lan: { available: true, running: false, done: 0, total: 0 } as SecuritySummary["lan_scan"],
  cve: { tool: "trivy", running: false } as SecuritySummary["cve"],
  agentsPending: 1,
  lanAdded: false,
  cveAdded: false,
};

const every = (s: SettingsDoc) => Number(s.values["security.every"] ?? 21600);

const HOW =
  "Empieza en 100 y resta 25 por cada critical, 5 por cada warn (35 como mucho) y 1 por cada info (5 como mucho), contando los hallazgos open; los accepted no restan. Sin critical, la nota más baja es C. A desde 90, B desde 75, C desde 60, D desde 40 y F debajo de 40.";

function summary(s: SettingsDoc): SecuritySummary {
  const open = findings.filter((f) => f.state === "open");
  const n = (sev: SecSeverity) => open.filter((f) => f.severity === sev).length;
  const counts = { ok: checks.filter((c) => c.result === "ok").length, info: n("info"), warn: n("warn"), crit: n("crit") };
  const score = Math.max(0, 100 - 25 * counts.crit - Math.min(5 * counts.warn, 35) - Math.min(counts.info, 5));
  const grade = score >= 90 ? "A" : score >= 75 ? "B" : score >= 60 ? "C" : score >= 40 ? "D" : "F";
  const ev = every(s);
  return {
    score,
    grade,
    how: HOW,
    counts,
    accepted: findings.filter((f) => f.state === "accepted").length,
    checks: checks.length,
    last_scan: st.lastScan,
    next_at: st.lastScan ? st.lastScan.ended + ev * 1000 : null,
    running: st.running,
    every: ev,
    lan_scan: { ...st.lan },
    cve: { ...st.cve },
    agents_pending: st.agentsPending,
  };
}

function checkList(): SecurityCheck[] {
  const ran = st.lastScan?.ended ?? 0;
  return checks.map((c) => ({
    ...c,
    open: findings.filter((f) => f.check === c.id && (f.host === c.host || c.host === "lan") && f.state === "open").length,
    ran_at: c.ran_at ?? (c.result === "skip" && c.id === "image_cves" ? 0 : ran),
  }));
}

function findingsEvent(): SecurityFindingsEvent {
  return {
    scan_at: st.lastScan?.ended ?? 0,
    open: findings.filter((f) => f.state === "open").map(({ id, check, category, host, severity, title, link }) => ({ id, check, category, host, severity, title, link })),
  };
}

type Res = { status: number; body: unknown };
type Publish = (topic: string, data: unknown) => void;

function finishScan(started: number, trigger: "manual" | "timer" | "start", pub: Publish, s: SettingsDoc) {
  const ended = Date.now();
  st.running = false;
  st.agentsPending = 0;
  st.lastScan = { started, ended, took_ms: ended - started, trigger };
  for (const f of findings) if (f.state !== "resolved") f.last_seen = ended;
  pub("security.summary", summary(s));
  pub("security.findings", findingsEvent());
}

function startScan(pub: Publish, s: SettingsDoc) {
  const started = Date.now();
  st.running = true;
  st.agentsPending = 2;
  setTimeout(() => {
    st.agentsPending = 1;
    pub("security.summary", summary(s));
  }, 1000);
  setTimeout(() => finishScan(started, "manual", pub, s), 2100);
}

function startLan(pub: Publish, s: SettingsDoc) {
  st.lan = { available: true, running: true, done: 0, total: 34, started: Date.now() };
  const t = setInterval(() => {
    st.lan.done = Math.min(st.lan.total, st.lan.done + 2);
    if (st.lan.done >= st.lan.total) {
      clearInterval(t);
      st.lan.running = false;
      st.lan.ended = Date.now();
      if (!st.lanAdded) {
        st.lanAdded = true;
        findings.push(
          mk({
            check: "lan_ports",
            category: "net",
            host: "192.0.2.57",
            resource: "tcp/445",
            severity: "info",
            title: "SMB abierto en 192.0.2.57",
            detail: "El device 192.0.2.57 comparte archivos por SMB. Está bien si es un NAS o una PC que comparte carpetas a propósito; si no, apagalo.",
            fix: "Revisá que la carpeta compartida pida usuario y que SMBv1 esté apagado.",
            link: "#/red",
            first_seen: Date.now(),
            last_seen: Date.now(),
          }),
        );
        pub("security.findings", findingsEvent());
      }
    }
    pub("security.summary", summary(s));
  }, 450);
}

function startCves(pub: Publish, s: SettingsDoc) {
  st.cve = { ...st.cve, running: true, error: undefined };
  setTimeout(() => {
    st.cve = { ...st.cve, running: false, last_at: Date.now() };
    if (!st.cveAdded) {
      st.cveAdded = true;
      findings.push(
        mk({
          check: "image_cves",
          category: "docker",
          host: "server",
          resource: "nginx:1.25",
          severity: "warn",
          title: "nginx:1.25 tiene 3 CVEs high",
          detail: "trivy encontró 3 vulnerabilidades HIGH con arreglo disponible en la imagen nginx:1.25 (paquetes libssl3 y libexpat1).",
          fix: "Bajá la imagen nueva y recreá el container.",
          command: "docker compose pull nginx && docker compose up -d nginx",
          link: "#/apps",
          first_seen: Date.now(),
          last_seen: Date.now(),
        }),
      );
      pub("security.findings", findingsEvent());
    }
    pub("security.summary", summary(s));
  }, 3500);
  pub("security.summary", summary(s));
}

/** Responde /api/security/...; null si no es de seguridad. */
export function securityHandle(method: string, p: string, q: URLSearchParams, body: unknown, s: SettingsDoc, pub: Publish): Res | null {
  if (!p.startsWith("/api/security/")) return null;
  if (p === "/api/security/summary") return { status: 200, body: summary(s) };
  if (p === "/api/security/checks") return { status: 200, body: checkList() };
  if (p === "/api/security/findings" && method === "GET") {
    const sev = q.get("severity") as SecSeverity | null;
    const cat = q.get("category") as SecCategory | null;
    const host = q.get("host");
    const state = q.get("state") as SecState | null;
    const list = findings
      .filter((f) => (!sev || rank[f.severity] >= rank[sev]) && (!cat || f.category === cat) && (!host || f.host === host) && (!state || f.state === state))
      .sort((a, b) => rank[b.severity] - rank[a.severity] || b.last_seen - a.last_seen);
    return { status: 200, body: structuredClone(list) };
  }
  if (p === "/api/security/scan" && method === "POST") {
    const b = (body ?? {}) as { lan_ports?: boolean; cves?: boolean };
    if (b.lan_ports) {
      if (!st.lan.available) return { status: 503, body: { error: "no está nmap en el server" } };
      if (st.lan.running) return { status: 409, body: { error: "ya hay un port scan de la LAN corriendo" } };
      startLan(pub, s);
    } else if (b.cves) {
      if (!st.cve.tool) return { status: 503, body: { error: "no está trivy ni grype en el server" } };
      if (st.cve.running) return { status: 409, body: { error: "ya se están buscando CVEs" } };
      startCves(pub, s);
    } else {
      if (st.running) return { status: 409, body: { error: "ya hay un escaneo corriendo" } };
      startScan(pub, s);
    }
    const sum = summary(s);
    pub("security.summary", sum);
    return { status: 202, body: sum };
  }
  const m = p.match(/^\/api\/security\/findings\/([^/]+)\/(accept|unaccept)$/);
  if (m && method === "POST") {
    const f = findings.find((x) => x.id === decodeURIComponent(m[1]));
    if (!f) return { status: 404, body: { error: "no existe ese hallazgo" } };
    if (m[2] === "accept") {
      const reason = String((body as { reason?: string } | undefined)?.reason ?? "").trim();
      if (!reason) return { status: 400, body: { error: "falta el motivo" } };
      if ([...reason].length > 300) return { status: 400, body: { error: "el motivo pasa de 300 caracteres" } };
      if (f.state === "resolved") return { status: 409, body: { error: "el hallazgo ya está resolved" } };
      f.state = "accepted";
      f.accepted_at = Date.now();
      f.accepted_reason = reason;
    } else {
      if (f.state !== "accepted") return { status: 409, body: { error: "el hallazgo no está accepted" } };
      f.state = "open";
      delete f.accepted_at;
      delete f.accepted_reason;
    }
    pub("security.summary", summary(s));
    return { status: 200, body: structuredClone(f) };
  }
  return null;
}

/** Al arrancar: el último resumen y los abiertos, como los repite el Bus al conectarse. */
export function securityLoop(pub: Publish, s: SettingsDoc) {
  pub("security.summary", summary(s));
  pub("security.findings", findingsEvent());
}
