package core

// Version es la versión de Sentinel (la misma que web/package.json).
const Version = "1.5.3"

// AgentVersion es la última versión de Sentinel que cambió algo del agente: su código
// (internal/agent, internal/sysinfo, internal/secfacts), el protocolo (agentproto.go) o lo que
// mide. Un agente en esta versión o una más nueva está al día aunque el server sea más nuevo:
// una versión que solo toca la web o el server no hace actualizar los agentes. Se sube a la
// versión nueva en el mismo commit que cambia algo de eso (ver CLAUDE.md). Nunca más nueva que
// Version.
const AgentVersion = "1.3.0"
