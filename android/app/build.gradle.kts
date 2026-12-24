plugins {
    alias(libs.plugins.android.application)
}

// Set by CI for the app a server image brings; see docs/android.md.
fun environment(name: String): String? = providers.environmentVariable(name).orNull?.takeIf { it.isNotBlank() }

android {
    namespace = "io.github.jeansy91.fjolka"
    compileSdk {
        version = release(37)
    }

    defaultConfig {
        applicationId = "io.github.jeansy91.fjolka"
        minSdk = 26
        // Not 37 yet: that needs the runtime permission for the local network,
        // where most Fjolka servers live, and the app doesn't ask for it.
        //noinspection OldTargetApi
        targetSdk = 36
        versionCode = environment("FJOLKA_VERSION_CODE")?.toInt() ?: 1
        versionName = environment("FJOLKA_VERSION_NAME") ?: "0.1.0-prototype"
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
    }

    val keystore = environment("FJOLKA_KEYSTORE")
    signingConfigs {
        if (keystore != null) {
            create("release") {
                storeFile = file(keystore)
                storeType = "pkcs12"
                storePassword = environment("FJOLKA_KEYSTORE_PASSWORD")
                keyAlias = "fjolka"
                keyPassword = storePassword
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            // Without the key the release APK is unsigned.
            signingConfig = signingConfigs.findByName("release")
        }
    }

    buildFeatures {
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    testOptions {
        unitTests {
            isIncludeAndroidResources = true
        }
    }

    lint {
        abortOnError = true
        checkDependencies = false
    }
}

dependencies {
    implementation(libs.androidx.activity)
    implementation(libs.androidx.core)
    implementation(libs.androidx.webkit)
    implementation(libs.media3.exoplayer)
    implementation(libs.media3.session)
    implementation(libs.media3.datasource)

    testImplementation(libs.junit)
    testImplementation(libs.robolectric)
    testImplementation(libs.androidx.test.core)
    testImplementation(libs.mockwebserver)
    testImplementation(libs.media3.test.utils)
    testImplementation(libs.media3.test.utils.robolectric)

    // On a device; see CarLibraryTest.
    androidTestImplementation(libs.junit)
    androidTestImplementation(libs.androidx.test.core)
    androidTestImplementation(libs.androidx.test.runner)
    androidTestImplementation(libs.androidx.test.junit)
}
