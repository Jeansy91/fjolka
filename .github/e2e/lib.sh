P=io.github.jeansy91.fjolka
D=.github/e2e
mkdir -p shots
shot() { adb exec-out screencap -p | python3 -c "import sys;b=sys.stdin.buffer.read();sys.stdout.buffer.write(b[max(b.find(b'\x89PNG'),0):])" > shots/$1.png; }
say() { echo "=== $*"; }
cdp() { adb forward tcp:9222 localabstract:webview_devtools_remote_$(adb shell pidof $P | tr -d '\r') >/dev/null; }
ev() { local i; for i in 1 2 3 4; do cdp; timeout 45 node $D/ev.mjs "$1" 2>/dev/null && return; sleep 4; done; echo "EV FAILED: $1"; return 1; }
sess() { adb shell dumpsys media_session | grep -A28 "package=$P" | grep -E "state=PlaybackState|metadata:|queueTitle|active=" | cut -c1-260; }
plays() { curl -s -b jar "localhost:8090/api/plays?limit=6" | python3 -c "import json,sys
for i in json.load(sys.stdin)['items'][:6]: print('  play',i['startedAt'],i['track']['title'],'skipped' if i['skipped'] else '')"; }
prep() {
  adb root; sleep 3; adb wait-for-device; adb reverse tcp:8090 tcp:8090
  adb shell "settings put global hide_error_dialogs 1; svc power stayon true; input keyevent 224; wm dismiss-keyguard" || true
  for i in $(seq 60); do [ "$(adb shell getprop sys.boot_completed | tr -d '\r')" = 1 ] && break; sleep 3; done; sleep 20
  adb shell pm disable-user --user 0 com.google.android.calendar >/dev/null 2>&1
  U=$(adb shell am get-current-user | tr -d '\r')
  adb install -r android/app/build/outputs/apk/debug/app-debug.apk
  adb shell cmd locale set-app-locales $P --user $U --locales de-DE
  adb shell input keyevent 3; sleep 5
}
setup() {
  for i in 1 2 3 4 5 6; do
    adb shell am start -W --user $U -n $P/.ui.MainActivity; sleep 8; rm -f u.xml
    adb shell uiautomator dump /sdcard/u.xml; adb pull /sdcard/u.xml u.xml >/dev/null
    grep -q EditText u.xml && break; sleep 8
  done
  shot 01-setup; grep -q EditText u.xml || { echo "SETUP FAILED"; adb logcat -d | grep -iE "jeansy|AndroidRuntime" | tail -60; emit; exit 1; }
  read -r x y < <(python3 -c "
import re;s=open('u.xml').read();m=re.search(r'EditText[^>]*bounds=\"\[(\d+),(\d+)\]\[(\d+),(\d+)\]',s);a=list(map(int,m.groups()));print((a[0]+a[2])//2,(a[1]+a[3])//2)")
  adb shell input tap $x $y; sleep 2; adb shell input text "localhost:8090"; sleep 1; adb shell input keyevent 66; sleep 12
  shot 02-login
  ev "location.href+' '+navigator.userAgent+' native:'+typeof window.fjolkaNative" || { echo "NO PAGE"; adb logcat -d | grep -iE "jeansy|AndroidRuntime|chromium" | tail -60; emit; exit 1; }
  ev "fetch('/api/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({username:'jens',password:'demo-passwort-1'})}).then(r=>r.status)"
  ev "localStorage.setItem('PARAGLIDE_LOCALE','de');location.href='/';1"; sleep 8
}
emit() { # screenshots through the log
  sudo apt-get install -y -qq webp >/dev/null 2>&1
  for f in shots/*.png; do cwebp -quiet -q 82 $f -o ${f%.png}.webp && echo "@@FILE $(basename ${f%.png}).webp" && base64 -w 180 ${f%.png}.webp && echo "@@END"; done
}
