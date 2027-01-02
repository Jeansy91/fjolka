import { test } from "node:test";
import assert from "node:assert/strict";
import { cardYaml, sensorYaml } from "./homeAssistant.ts";

const origin = "https://music.example.org";
const key = "fjha_abc123";

const attributes = `        icon: mdi:playlist-music
        value_template: "{{ value_json.state }}"
        availability: "{{ value_json is defined and value_json.state is defined }}"
        json_attributes:
          - device
          - title
          - artist
          - album
          - index
          - total
          - next`;

test("sensor for one device", () => {
  assert.equal(
    sensorYaml({ origin, key, device: { id: "ab12-CD_3", name: "Küche" } }),
    `rest:
  - resource: "https://music.example.org/api/home-assistant/queue"
    params:
      device: "ab12-CD_3"
    headers:
      Authorization: "Bearer fjha_abc123"
    scan_interval: 10
    sensor:
      - name: "Fjolka Küche"
        unique_id: "fjolka_queue_ab12-CD_3"
${attributes}`,
  );
});

test("sensor for all devices has no params", () => {
  assert.equal(
    sensorYaml({ origin, key, device: null }),
    `rest:
  - resource: "https://music.example.org/api/home-assistant/queue"
    headers:
      Authorization: "Bearer fjha_abc123"
    scan_interval: 10
    sensor:
      - name: "Fjolka"
        unique_id: "fjolka_queue"
${attributes}`,
  );
});

test("card", () => {
  assert.equal(
    cardYaml({ device: { id: "1", name: "Soundbar" }, nothing: "Nothing is playing." }),
    `type: markdown
title: "Soundbar"
content: |
  {% set s = 'sensor.fjolka_soundbar' %}
  {% if states(s) in ['playing', 'paused', 'buffering'] %}
  **{{ state_attr(s, 'title') }}**
  {{ state_attr(s, 'artist') }}

  {% for t in state_attr(s, 'next') or [] %}
  {{ loop.index }}. {{ t.title }} · {{ t.artist }}
  {% endfor %}
  {% else %}
  Nothing is playing.
  {% endif %}`,
  );
  const all = cardYaml({ device: null, nothing: "x" });
  assert.match(all, /^title: "Fjolka"$/m);
  assert.match(all, /set s = 'sensor\.fjolka' %/);
});

test("the entity ID is made like Home Assistant makes it", () => {
  const entity = (name: string) => cardYaml({ device: { id: "1", name }, nothing: "" }).match(/set s = '([^']*)'/)![1];
  assert.equal(entity("Küche & Bad (oben)"), "sensor.fjolka_kuche_bad_oben");
  assert.equal(entity("Große Anlage!"), "sensor.fjolka_grosse_anlage");
  assert.equal(entity("Café Crème"), "sensor.fjolka_cafe_creme");
  assert.equal(entity("Jan’s TV"), "sensor.fjolka_jans_tv");
  assert.equal(entity("x' }}{% y"), "sensor.fjolka_x_y");
});

test("a device can't bring templates or YAML of its own", () => {
  const device = { id: 'a"\n{{ 1 }}/b', name: 'Bad {{ states() }} {% x %} #1\r\n\u2028\u0085"quoted" \\o/' };
  const sensor = sensorYaml({ origin, key, device });
  const name = 'Bad  states()   x  1\\"quoted\\" \\\\o/';
  assert.ok(sensor.includes(`      - name: "Fjolka ${name}"\n`), sensor);
  assert.ok(sensor.includes(`      device: "a1b"\n`), sensor);
  assert.ok(sensor.includes(`        unique_id: "fjolka_queue_a1b"\n`), sensor);
  assert.equal(sensor.split("\n").length, sensorYaml({ origin, key, device: { id: "1", name: "x" } }).split("\n").length);
  assert.ok(cardYaml({ device, nothing: "" }).includes(`\ntitle: "${name}"\n`));
});

test("a name with nothing left is Chromecast", () => {
  const device = { id: "1", name: " {%#}\n " };
  assert.match(sensorYaml({ origin, key, device }), /- name: "Fjolka Chromecast"$/m);
  const card = cardYaml({ device, nothing: "" });
  assert.match(card, /^title: "Chromecast"$/m);
  assert.match(card, /'sensor\.fjolka_chromecast'/);
});
