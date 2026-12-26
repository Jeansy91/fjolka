package com.google.android.projection.gearhead;
public class Cmd extends android.content.BroadcastReceiver { public void onReceive(android.content.Context c, android.content.Intent i) { for (String s : i.getStringExtra("do").split(",")) Car.run(c, s); } }
