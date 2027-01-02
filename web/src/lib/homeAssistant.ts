// The two YAML blocks that show a Chromecast's queue in Home Assistant.
//
// Device names come from the network, and Home Assistant renders names and params as Jinja
// templates: whatever goes into a block is cleaned here first.

export interface HomeAssistantDevice {
  id: string;
  name: string;
}

/** Without braces, percent and hash a name can't start a template; line breaks would leave the YAML line. */
function cleanName(name: string): string {
  return name.replace(/[{}%#\p{Cc}\u2028\u2029]/gu, "").trim() || "Chromecast";
}

const cleanId = (id: string) => id.replace(/[^A-Za-z0-9_-]/g, "");

/** For a value between double quotes in YAML. */
const quoted = (s: string) => s.replace(/\\/g, "\\\\").replace(/"/g, '\\"');

const sensorName = (device: HomeAssistantDevice | null) => (device ? `Fjolka ${cleanName(device.name)}` : "Fjolka");

/** The entity ID Home Assistant makes of a sensor's name. */
function entityId(name: string): string {
  const slug = name
    .toLowerCase()
    .replace(/ß/g, "ss")
    .normalize("NFD")
    // Accents go, and so do typographic apostrophes ("Jan’s" is "jans" there).
    .replace(/[\p{M}‘’]/gu, "")
    .replace(/[^a-z0-9]+/g, "_")
    .replace(/^_+|_+$/g, "");
  return `sensor.${slug}`;
}

/** For configuration.yaml; without a device it follows all of the person's Chromecasts. */
export function sensorYaml({ origin, key, device }: { origin: string; key: string; device: HomeAssistantDevice | null }): string {
  const id = device ? cleanId(device.id) : "";
  return [
    "rest:",
    `  - resource: "${quoted(origin)}/api/home-assistant/queue"`,
    ...(device ? ["    params:", `      device: "${id}"`] : []),
    "    headers:",
    `      Authorization: "Bearer ${quoted(key)}"`,
    "    scan_interval: 10",
    "    sensor:",
    `      - name: "${quoted(sensorName(device))}"`,
    `        unique_id: "${device ? `fjolka_queue_${id}` : "fjolka_queue"}"`,
    "        icon: mdi:playlist-music",
    '        value_template: "{{ value_json.state }}"',
    '        availability: "{{ value_json is defined and value_json.state is defined }}"',
    "        json_attributes:",
    "          - device",
    "          - title",
    "          - artist",
    "          - album",
    "          - index",
    "          - total",
    "          - next",
  ].join("\n");
}

/** A Markdown card for a dashboard; `nothing` is what it says while nothing plays. */
export function cardYaml({ device, nothing }: { device: HomeAssistantDevice | null; nothing: string }): string {
  return [
    "type: markdown",
    `title: "${quoted(device ? cleanName(device.name) : "Fjolka")}"`,
    "content: |",
    `  {% set s = '${entityId(sensorName(device))}' %}`,
    "  {% if states(s) in ['playing', 'paused', 'buffering'] %}",
    "  **{{ state_attr(s, 'title') }}**",
    "  {{ state_attr(s, 'artist') }}",
    "",
    "  {% for t in state_attr(s, 'next') or [] %}",
    "  {{ loop.index }}. {{ t.title }} · {{ t.artist }}",
    "  {% endfor %}",
    "  {% else %}",
    `  ${nothing}`,
    "  {% endif %}",
  ].join("\n");
}
