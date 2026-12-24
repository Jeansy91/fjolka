plugins { id("com.android.application") version "9.5.3" }
android { namespace = "com.google.android.projection.gearhead"; compileSdk { version = release(37) }
  defaultConfig { applicationId = namespace; minSdk = 30; targetSdk = 34 } }
