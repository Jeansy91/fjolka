// Test sender for the custom web receiver (receiver.js): connects, says hello, plays two songs and
// notes what the receiver confirms and what the person sees on the display.
'use strict';

(() => {
  const NAMESPACE = 'urn:x-cast:fjolka';
  const ID_KEY = 'fjolka.casttest.appId';
  const HELLO_WAIT_S = 6;
  const AUTO_GAP_MS = 15000;
  const SDK_TIMEOUT_MS = 10000;
  const SONGS = {
    song1: { file: 'test-1.mp3', title: 'Nordwind', artist: 'Testband Eins' },
    song2: { file: 'test-2.mp3', title: 'Mitternacht', artist: 'Testband Zwei' },
  };
  const MOMENTS = { start: 'Beim Start', song1: 'Bei Testsong 1', song2: 'Bei Testsong 2' };
  const CHOICES = ['Text stimmt', 'Nur „Fjolka“', 'Etwas anderes', 'Nichts'];

  const $ = (id) => document.getElementById(id);
  const appIdInput = $('app-id');
  const deviceInput = $('device');

  let context = null;
  let session = null;
  let moment = null;
  let waitTimer = 0;
  let autoTimer = 0;
  let loadNumber = 0;
  let used = { appId: '', device: '' };
  let receiverDevice = '';

  const emptyResults = () =>
    Object.fromEntries(Object.keys(MOMENTS).map((key) => [key, { expected: '', receiver: '', session: '' }]));
  let results = emptyResults();

  const setError = (id, text) => {
    $(id).textContent = text;
    $(id).hidden = !text;
  };

  const codeOf = (error) => (typeof error === 'string' ? error : error?.code || 'unbekannt');

  // --- Fields ---

  const fromUrl = new URLSearchParams(location.search).get('id');
  let stored = '';
  try {
    stored = localStorage.getItem(ID_KEY) || '';
  } catch {
    /* storage is blocked */
  }
  appIdInput.value = (fromUrl || stored).trim().toUpperCase();
  appIdInput.addEventListener('input', () => {
    appIdInput.value = appIdInput.value.toUpperCase();
    setError('app-id-error', '');
  });

  for (const [key, label] of Object.entries(MOMENTS)) {
    const set = document.createElement('fieldset');
    const legend = document.createElement('legend');
    legend.textContent = label;
    set.append(legend);
    for (const choice of CHOICES) {
      const row = document.createElement('label');
      row.className = 'choice';
      const radio = document.createElement('input');
      radio.type = 'radio';
      radio.name = key;
      radio.value = choice;
      row.append(radio, choice);
      set.append(row);
    }
    $('moments').append(set);
  }

  // --- Display of the state ---

  const render = () => {
    const current = moment ? results[moment] : null;
    $('expected').textContent = current ? current.expected : 'Noch nichts.';
    $('receiver-text').textContent = current?.receiver || 'Noch keine.';
    $('session-text').textContent = current?.session || 'Noch keiner.';
  };

  const enableSongs = (on) => {
    for (const id of ['song-1', 'song-2', 'auto']) $(id).disabled = !on;
  };

  const setConnected = (on) => {
    $('connect').hidden = on;
    $('stop').hidden = !on;
    appIdInput.disabled = on;
    deviceInput.disabled = on;
  };

  // --- Session ---

  const readStatusText = () => {
    const text = session?.getSessionObj()?.statusText;
    if (!moment || !text) return;
    results[moment].session = text;
    render();
  };

  const onMessage = (namespace, message) => {
    let data;
    try {
      data = typeof message === 'string' ? JSON.parse(message) : message;
    } catch {
      return;
    }
    if (data?.type !== 'status' || !moment) return;
    results[moment].receiver = String(data.text ?? '');
    receiverDevice = String(data.device ?? '');
    render();
  };

  const onConnected = () => {
    const next = context.getCurrentSession();
    if (!next || next === session) return;
    session = next;
    used = { appId: appIdInput.value, device: deviceInput.value.trim() || 'Mein Handy' };
    receiverDevice = '';
    results = emptyResults();
    for (const radio of document.querySelectorAll('#moments input')) radio.checked = false;
    moment = 'start';
    results.start.expected = `Fjolka · ${used.device}`;
    setConnected(true);
    setError('connect-error', '');
    setError('load-error', '');
    $('connection').textContent = `Verbunden mit ${session.getCastDevice()?.friendlyName || 'der Soundbar'}.`;
    $('copy-status').textContent = '';
    $('summary').hidden = true;
    render();

    session.addMessageListener(NAMESPACE, onMessage);
    const own = session;
    session.getSessionObj()?.addUpdateListener(() => {
      if (session === own) readStatusText();
    });

    const failed = () =>
      setError('connect-error', 'Der Gerätename konnte nicht an die Soundbar gesendet werden. Tippe auf „Beenden“ und versuche es noch einmal.');
    session.sendMessage(NAMESPACE, { type: 'hello', device: used.device }).then((error) => error && failed(), failed);

    let left = HELLO_WAIT_S;
    const look = () => {
      $('look').textContent = `Schau jetzt auf das Display. Dort sollte stehen: Fjolka · ${used.device} (noch ${left} Sekunden)`;
    };
    $('look').hidden = false;
    $('playing').textContent = 'Gleich kannst du die Songs starten.';
    look();
    clearInterval(waitTimer);
    waitTimer = setInterval(() => {
      left -= 1;
      if (left > 0) return look();
      clearInterval(waitTimer);
      readStatusText();
      $('look').hidden = true;
      $('playing').textContent = 'Du kannst jetzt die Songs starten.';
      enableSongs(true);
    }, 1000);
  };

  const onDisconnected = () => {
    if (!session) return;
    session = null;
    loadNumber += 1;
    clearInterval(waitTimer);
    clearTimeout(autoTimer);
    enableSongs(false);
    setConnected(false);
    $('look').hidden = true;
    $('connection').textContent = 'Die Verbindung ist beendet.';
    $('playing').textContent = 'Verbinde zuerst die Soundbar.';
  };

  const connectFailed = (error) => {
    const code = codeOf(error);
    const hint =
      'Ist der Receiver veröffentlicht? Wenn nicht: Ist die Soundbar in der Cast-Konsole als Testgerät eingetragen und wurde sie danach neu gestartet?';
    let text;
    if (code === 'cancel') text = `Es wurde keine Soundbar gewählt. Falls sie nicht in der Liste stand: ${hint}`;
    else if (code === 'receiver_unavailable') text = `Es wurde keine passende Soundbar gefunden. ${hint}`;
    else text = `Die App konnte auf der Soundbar nicht starten (Fehler: ${code}). Prüfe die Application-ID. ${hint}`;
    setError('connect-error', text);
    $('connection').textContent = 'Noch nicht verbunden.';
  };

  $('connect').addEventListener('click', () => {
    const id = appIdInput.value.trim().toUpperCase();
    appIdInput.value = id;
    if (!/^[0-9A-F]{8}$/.test(id)) {
      setError('app-id-error', 'Die Application-ID muss aus genau 8 Zeichen bestehen. Erlaubt sind die Ziffern 0 bis 9 und die Buchstaben A bis F.');
      appIdInput.focus();
      return;
    }
    try {
      localStorage.setItem(ID_KEY, id);
    } catch {
      /* storage is blocked */
    }
    setError('app-id-error', '');
    setError('connect-error', '');
    $('connection').textContent = 'Wähle jetzt deine Soundbar in der Liste.';
    try {
      context.setOptions({ receiverApplicationId: id, autoJoinPolicy: chrome.cast.AutoJoinPolicy.PAGE_SCOPED });
      context.requestSession().then((error) => (error ? connectFailed(error) : onConnected()), connectFailed);
    } catch (error) {
      connectFailed(error);
    }
  });

  $('stop').addEventListener('click', () => {
    context.endCurrentSession(true);
    onDisconnected();
  });

  // --- Songs ---

  const play = async (key) => {
    if (!session) return false;
    const number = ++loadNumber;
    const song = SONGS[key];
    moment = key;
    Object.assign(results[key], { expected: `${song.title} · ${song.artist}`, receiver: '', session: '' });
    setError('load-error', '');
    $('playing').textContent = `${song.title} wird geladen.`;
    render();
    let error;
    try {
      const info = new chrome.cast.media.MediaInfo(new URL(song.file, location.href).href, 'audio/mpeg');
      info.streamType = chrome.cast.media.StreamType.BUFFERED;
      const metadata = new chrome.cast.media.MusicTrackMediaMetadata();
      metadata.title = song.title;
      metadata.artist = song.artist;
      metadata.images = [new chrome.cast.Image(new URL('mark.png', location.href).href)];
      info.metadata = metadata;
      error = await session.loadMedia(new chrome.cast.media.LoadRequest(info));
    } catch (e) {
      error = e || 'unbekannt';
    }
    // A later song or the end of the session has taken over.
    if (number !== loadNumber) return false;
    if (error) {
      setError('load-error', `Der Song konnte nicht geladen werden (Fehler: ${codeOf(error)}). Versuche es noch einmal.`);
      $('playing').textContent = 'Gerade läuft kein Song.';
      return false;
    }
    $('playing').textContent = `Jetzt läuft: ${song.title} von ${song.artist}.`;
    return true;
  };

  const playByHand = (key) => {
    clearTimeout(autoTimer);
    play(key);
  };
  $('song-1').addEventListener('click', () => playByHand('song1'));
  $('song-2').addEventListener('click', () => playByHand('song2'));
  $('auto').addEventListener('click', async () => {
    clearTimeout(autoTimer);
    if (!(await play('song1'))) return;
    $('playing').textContent += ' In 15 Sekunden folgt Testsong 2.';
    autoTimer = setTimeout(() => play('song2'), AUTO_GAP_MS);
  });

  // --- Result ---

  const summary = () => {
    const lines = [
      'Fjolka Cast-Test',
      `Application-ID: ${used.appId || appIdInput.value || '-'}`,
      `Gerätename beim Receiver: ${receiverDevice || 'keine Antwort'}`,
    ];
    for (const [key, label] of Object.entries(MOMENTS)) {
      const r = results[key];
      lines.push(
        '',
        `${label}:`,
        `  Erwartet: ${r.expected || '-'}`,
        `  Receiver meldet: ${r.receiver || '-'}`,
        `  Statustext der Sitzung: ${r.session || '-'}`,
        `  Gesehen: ${document.querySelector(`input[name="${key}"]:checked`)?.value || 'nicht angegeben'}`,
      );
    }
    return lines.join('\n');
  };

  $('copy').addEventListener('click', async () => {
    const text = summary();
    try {
      await navigator.clipboard.writeText(text);
      $('summary').hidden = true;
      $('copy-status').textContent = 'Das Ergebnis wurde kopiert.';
    } catch {
      $('summary').value = text;
      $('summary').hidden = false;
      $('summary').focus();
      $('summary').select();
      $('copy-status').textContent = 'Das Kopieren ging nicht von selbst. Kopiere den markierten Text aus dem Feld.';
    }
  });

  // --- Cast SDK ---

  let sdkTimer = 0;
  const sdkMissing = () => {
    clearTimeout(sdkTimer);
    if (context) return;
    setError('sdk-error', 'Die Cast-Funktion ist hier nicht verfügbar. Öffne diese Seite in Chrome oder Edge und über eine Adresse mit https.');
  };

  window.__onGCastApiAvailable = (available) => {
    if (!available || !window.cast?.framework || !window.chrome?.cast) return sdkMissing();
    clearTimeout(sdkTimer);
    setError('sdk-error', '');
    context = cast.framework.CastContext.getInstance();
    context.addEventListener(cast.framework.CastContextEventType.SESSION_STATE_CHANGED, (event) => {
      const state = cast.framework.SessionState;
      if (event.sessionState === state.SESSION_STARTED || event.sessionState === state.SESSION_RESUMED) onConnected();
      else if (event.sessionState === state.SESSION_ENDED) onDisconnected();
    });
    $('connect').disabled = false;
  };
  sdkTimer = setTimeout(sdkMissing, SDK_TIMEOUT_MS);
  $('cast-sdk').addEventListener('error', sdkMissing);
})();
