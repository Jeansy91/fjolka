// Fjolka's custom web receiver: plays like the default player and puts a text of its own on the
// device through setApplicationState: "Fjolka · <device>" after a hello, "Title · Artist" per song.
// Cast devices can have an old browser that is never updated, where newer syntax would keep the
// receiver from starting. Keep to ES2015: no ?., no optional catch binding, no \p{} in patterns.
'use strict';

(() => {
  const NAMESPACE = 'urn:x-cast:fjolka';
  const APP_NAME = 'Fjolka';
  const MAX_LENGTH = 120;

  const context = cast.framework.CastReceiverContext.getInstance();
  const playerManager = context.getPlayerManager();

  // The name of the sending device, from a hello or from a LOAD.
  let device = '';

  const clean = (value) => {
    if (typeof value !== 'string') return '';
    const text = value.replace(/[\u0000-\u001f\u007f-\u009f]+/g, ' ').replace(/\s+/g, ' ').trim();
    // By code points, so no character is cut in half.
    return Array.from(text).slice(0, MAX_LENGTH).join('').trim();
  };

  const join = (...parts) => parts.filter(Boolean).join(' · ');

  // Without a sender ID the message goes to all senders.
  const report = (text, senderId) => {
    try {
      context.sendCustomMessage(NAMESPACE, senderId, { type: 'status', text, device });
    } catch (e) {
      console.warn('status not sent', e);
    }
  };

  const show = (text, senderId) => {
    context.setApplicationState(text);
    report(text, senderId);
  };

  context.addCustomMessageListener(NAMESPACE, (event) => {
    const message = event.data;
    if (!message || message.type !== 'hello') return;
    device = clean(message.device);
    show(join(APP_NAME, device), event.senderId);
  });

  playerManager.setMessageInterceptor(cast.framework.messages.MessageType.LOAD, (request) => {
    // Whatever goes wrong with the text must not stop the song.
    try {
      const media = request.media || {};
      const metadata = media.metadata || {};
      device = clean((media.customData || {}).device) || clean((request.customData || {}).device) || device;
      show(join(clean(metadata.title), clean(metadata.artist)) || APP_NAME);
    } catch (e) {
      console.warn('status text not set', e);
    }
    return request;
  });

  const options = new cast.framework.CastReceiverOptions();
  options.customNamespaces = { [NAMESPACE]: cast.framework.system.MessageType.JSON };
  context.start(options);
})();
