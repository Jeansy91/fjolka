. .github/e2e/lib.sh
prep
adb install -r .github/e2e/fakecar/build/outputs/apk/debug/fakecar-debug.apk
G=com.google.android.projection.gearhead
car() { adb shell am start -n $G/.Screen --activity-single-top --es do "$1" >/dev/null; sleep ${2:-3}; }   # the car's screen is visible
bg() { adb shell am broadcast -n $G/.Cmd --es do "$1" >/dev/null; sleep ${2:-3}; }                     # nothing of it is visible
mark() { say "$*"; adb logcat -c; }
tell() { adb logcat -d -v time -s FakeCar:I CarAutoplay:V AndroidRuntime:E | grep -vE "beginning of|^$" | cut -c7-260; adb logcat -d | grep -iE "hardening|NotAllowedException" | cut -c1-250 | head -5; }
die() { adb shell input keyevent 3; sleep 2; adb shell "kill -9 \$(pidof $P); $1"; adb shell am force-stop $G; sleep 4; echo "fjolka pid: $(adb shell pidof $P)"; }
setup
ev "location.href='/albums/3';1"; sleep 6
ev "[...document.querySelectorAll('main button')].find(b=>/^Alle abspielen/.test((b.innerText.trim()||b.ariaLabel||'')))?.click();1"; sleep 9
ev "location.href='/settings/playback';1"; sleep 5; ev "[location.pathname, document.querySelector('[aria-labelledby=car-autoplay]')?.getAttribute('aria-checked')]"
ev "document.querySelector('[aria-labelledby=car-autoplay]')?.scrollIntoView({block:'center'});1"; sleep 1; shot 01-settings-app
sess
mark "1 app dead, phone connects to the car: goes on where it stopped"; die; adb logcat -c; car attach,project 9; car show; tell
mark "2 Android Auto takes permanent focus"; car focus 9; car show; tell
mark "3 shuffle on, off"; car "Zufällig" 4; adb shell cmd statusbar expand-notifications; sleep 3; shot 02-shuffle; adb shell cmd statusbar collapse; car "Zufällig aus" 4; tell
car "Zufällig aus" 1; car "Zufällig" 1
mark "4 the listener pauses, the app attaches again: stays quiet"; car pause; car detach; car attach 6; car show; tell
mark "4b playing again by hand"; car play 4; car pause 14; tell
mark "5 short loss of the connection: stays quiet"; car detach,unproject 14; car attach,project 6; car show; tell
mark "6 app dead, nothing of the car visible (broadcast only)"; die; adb logcat -c; bg attach,project 10; bg show; tell
mark "7 nothing stored: discovery mix"; bg pause; die "run-as $P rm files/playback.json"; adb logcat -c; car attach,project 12; car show; tell; plays
mark "8 projection comes 6 s after the app was attached"; die; adb logcat -c; car attach 6; car project 6; car show; tell
mark "9 server only reachable after 25 s"; die; adb reverse --remove tcp:8090; adb logcat -c; car attach,project 25; adb reverse tcp:8090 tcp:8090; sleep 15; car show; tell
mark "10 switched off: quiet; Android Auto's own play works"; adb shell am start -W -n $P/.ui.MainActivity >/dev/null; sleep 9; ev "location.href='/settings/playback';1"; sleep 5; ev "document.querySelector('[aria-labelledby=car-autoplay]').click();1"; sleep 2; die; adb logcat -c; car attach,project 8; car show; tell; mark "10b"; car play 6; car show; tell
mark "11 nothing stored, own play"; die "run-as $P rm files/playback.json"; adb logcat -c; car attach,project 5; car play 9; car show; tell
say crashes; adb logcat -d -b crash | tail -20
emit
