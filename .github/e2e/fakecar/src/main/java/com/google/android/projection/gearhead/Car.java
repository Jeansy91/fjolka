package com.google.android.projection.gearhead;
import android.content.*; import android.media.*; import android.media.browse.MediaBrowser; import android.media.session.*; import android.util.Log;
/** What Android Auto does with a media app, as far as the test needs it. */
class Car {
  static MediaBrowser browser; static MediaController controller;
  static void log(String s) { Log.i("FakeCar", s); }
  static void run(Context c, String what) {
    Context app = c.getApplicationContext(); log("> " + what);
    switch (what) {
      case "project": set(app, 2); break;
      case "unproject": set(app, 0); break;
      case "attach": attach(app); break;
      case "detach": if (browser != null) browser.disconnect(); browser = null; controller = null; break;
      case "play": controller.getTransportControls().play(); break;
      case "pause": controller.getTransportControls().pause(); break;
      case "focus": // Android Auto takes permanent focus when a session starts
        int r = app.getSystemService(AudioManager.class).requestAudioFocus(new AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
          .setAudioAttributes(new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_MEDIA).build()).setOnAudioFocusChangeListener(f -> log("focus " + f)).build());
        log("focus request " + r); break;
      default: // a custom action by its name
        if (controller != null) for (PlaybackState.CustomAction a : controller.getPlaybackState().getCustomActions()) if (a.getName().toString().equals(what)) { controller.getTransportControls().sendCustomAction(a, null); log("sent " + a.getAction()); }
    }
    show();
  }
  static void set(Context c, int state) { Connection.state = state; c.sendBroadcast(new Intent("androidx.car.app.connection.action.CAR_CONNECTION_UPDATED")); }
  static void attach(Context app) {
    browser = new MediaBrowser(app, new ComponentName("io.github.jeansy91.fjolka", "io.github.jeansy91.fjolka.service.PlaybackService"), new MediaBrowser.ConnectionCallback() {
      public void onConnected() { controller = new MediaController(app, browser.getSessionToken()); log("attached"); show(); }
      public void onConnectionFailed() { log("ATTACH FAILED"); }
      public void onConnectionSuspended() { log("suspended"); }
    }, null); browser.connect();
  }
  static void show() {
    if (controller == null) return; PlaybackState s = controller.getPlaybackState(); if (s == null) return;
    StringBuilder b = new StringBuilder(); for (PlaybackState.CustomAction a : s.getCustomActions()) b.append(a.getName()).append(", ");
    MediaMetadata m = controller.getMetadata();
    log("state " + s.getState() + " at " + s.getPosition() + " '" + (m == null ? null : m.getString(MediaMetadata.METADATA_KEY_TITLE)) + "' queue '" + controller.getQueueTitle() + "' buttons: " + b);
  }
}
