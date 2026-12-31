package core

// Protocolo entre una placa (un ESP32 con la librería sentinel-esp) y el server: POST
// /device/push y GET /device/firmware/{id} en la dirección de hosts.device_listen, que es
// aparte de la UI. Es distinto del de los agentes: la placa no tiene hora, procesos ni discos,
// y su firmware no sale de los releases de Sentinel.

// DevicePush es lo que manda una placa en cada envío.
type DevicePush struct {
	Chip     int    `json:"chip"`     // chip_id de la imagen del ESP-IDF (ver hosts/firmware.go)
	Library  string `json:"library"`  // "sentinel-esp/0.1.0"
	Hostname string `json:"hostname"` // el que usa en la red
	Version  string `json:"version"`  // git describe del proyecto al compilar
	Firmware string `json:"firmware"` // id del firmware que corre
	// Rejected: id del último firmware que no pasó la prueba y se deshizo ("" si ninguno).
	Rejected string `json:"rejected"`
	UptimeMS int64  `json:"uptime_ms"`
	Reset    string `json:"reset"`    // motivo del último reinicio: power on, software, panic, watchdog...
	AppSize  uint64 `json:"app_size"` // bytes del programa
	AppMax   uint64 `json:"app_max"`  // lo más grande que entra por WiFi

	HeapTotal uint64   `json:"heap_total"`
	HeapFree  uint64   `json:"heap_free"`
	HeapMin   uint64   `json:"heap_min"`   // lo menos que hubo libre desde que arrancó
	HeapBlock uint64   `json:"heap_block"` // el bloque libre más grande
	RSSI      int      `json:"rssi"`       // dBm
	TempC     *float64 `json:"temp_c"`     // del chip; el ESP32 clásico no la mide

	Info        []DeviceField `json:"info"` // datos propios del programa
	Logs        []DeviceLog   `json:"logs"`
	Dropped     int           `json:"dropped"`      // líneas que no entraron en la memoria de la placa
	UpdateError string        `json:"update_error"` // por qué falló la última descarga
}

type DeviceField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// DeviceLog es una línea de log de la placa. MS va contado desde que arrancó: el server le pone
// la hora.
type DeviceLog struct {
	MS    int64  `json:"ms"`
	Level string `json:"level"`
	Msg   string `json:"msg"`
}

// DeviceResponse le dice a la placa cómo seguir.
type DeviceResponse struct {
	Interval int          `json:"interval"` // segundos hasta el próximo envío
	Update   *DeviceOffer `json:"update,omitempty"`
}

// DeviceOffer es el firmware que tiene que bajar. Se repite hasta que la placa vuelve con él o falla.
type DeviceOffer struct {
	ID   string `json:"id"`
	MD5  string `json:"md5"`
	Size int64  `json:"size"`
}

// DeviceInfo es lo propio de una placa en el resumen de un equipo.
type DeviceInfo struct {
	Library   string        `json:"library"`
	Firmware  string        `json:"firmware"`
	Reset     string        `json:"reset"`
	AppSize   uint64        `json:"app_size"`
	AppMax    uint64        `json:"app_max"`
	HeapMin   uint64        `json:"heap_min"`
	HeapBlock uint64        `json:"heap_block"`
	RSSI      int           `json:"rssi"`
	Info      []DeviceField `json:"info"`
}
