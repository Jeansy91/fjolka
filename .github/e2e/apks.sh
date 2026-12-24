# Release APKs v100..v400 with throwaway keys; v400 with a foreign one.
set -e; mkdir -p apks appdir; T=$(mktemp -d)
for k in good bad; do keytool -genkeypair -keystore $T/$k.p12 -storetype PKCS12 -storepass throwaway -alias fjolka -keyalg RSA -keysize 2048 -dname CN=$k -validity 1000 >/dev/null 2>&1; done
export FJOLKA_KEYSTORE_PASSWORD=throwaway
X=""; for v in 100 200 300 350 400; do
  export FJOLKA_KEYSTORE=$T/good.p12; [ $v = 400 ] && export FJOLKA_KEYSTORE=$T/bad.p12
  [ $v = 350 ] && { sed -i 's/targetSdk = 36/targetSdk = 30/' android/app/build.gradle.kts; X="-x lintVitalRelease"; }  # Android asks before installing this one
  (cd android && FJOLKA_VERSION_CODE=$v FJOLKA_VERSION_NAME=0.$v ./gradlew -q assembleRelease $X)
  sed -i 's/targetSdk = 30/targetSdk = 36/' android/app/build.gradle.kts
  cp android/app/build/outputs/apk/release/app-release.apk apks/$v.apk
done; ls -la apks
