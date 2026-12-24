package com.google.android.projection.gearhead;
import android.content.*; import android.database.*; import android.net.Uri;
public class Connection extends ContentProvider {
  static volatile int state = 0;
  public boolean onCreate() { return true; }
  public Cursor query(Uri u, String[] p, String s, String[] a, String o) { MatrixCursor c = new MatrixCursor(new String[]{"CarConnectionState"}); c.addRow(new Object[]{state}); return c; }
  public String getType(Uri u) { return null; }
  public Uri insert(Uri u, ContentValues v) { return null; }
  public int delete(Uri u, String s, String[] a) { return 0; }
  public int update(Uri u, ContentValues v, String s, String[] a) { return 0; }
}
