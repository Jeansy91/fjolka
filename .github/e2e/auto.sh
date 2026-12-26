. .github/e2e/lib.sh
prep
adb install -r .github/e2e/fakecar/build/outputs/apk/debug/fakecar-debug.apk
G=com.google.android.projection.gearhead
car() { adb shell am start -n $G/.Screen --activity-single-top --es do "$1" >/dev/null; sleep ${2:-3}; }
tell() { adb logcat -d -v time -s FakeCar:I CarAutoplay:V AndroidRuntime:E | grep -vE "beginning of|^$" | cut -c7-300; adb logcat -c; }
setup
ev "location.href='/albums/3';1"; sleep 6
ev "[...document.querySelectorAll('main button')].find(b=>/^Alle abspielen/.test((b.innerText.trim()||b.ariaLabel||'')))?.click();1"; sleep 9
sess; adb logcat -c
say "attached, no car"; car attach 5; car show; tell
say "car connected"; car project 6; car show; tell; sess
say "car gone"; car unproject 6; car show; tell
adb shell am force-stop $G; adb shell cmd media_session dispatch pause; sleep 3
say "car library"; adb logcat -c; adb install -r -t android/app/build/outputs/apk/androidTest/debug/app-debug-androidTest.apk
adb shell am instrument -w -r $P.test/androidx.test.runner.AndroidJUnitRunner | grep -vE "INSTRUMENTATION_STATUS: (class|current|id|numtests)"
adb logcat -d -s CarLibraryTest:I | cut -c1-260 | tail -120; plays
say crashes; adb logcat -d -b crash | tail -20
emit
