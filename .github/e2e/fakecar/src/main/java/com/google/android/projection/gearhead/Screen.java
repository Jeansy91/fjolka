package com.google.android.projection.gearhead;
public class Screen extends android.app.Activity {
  protected void onCreate(android.os.Bundle b) { super.onCreate(b); for (String s : getIntent().getStringExtra("do").split(",")) Car.run(this, s); }
  protected void onNewIntent(android.content.Intent i) { super.onNewIntent(i); for (String s : i.getStringExtra("do").split(",")) Car.run(this, s); }
}
