plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.android)
    alias(libs.plugins.kotlin.compose)
}

android {
    namespace = "dev.linker.android"
    compileSdk = 35

    defaultConfig {
        // Final once published: docs/android-plan.md §6.
        applicationId = "dev.linker.android"
        minSdk = 26
        targetSdk = 35
        // release.yml passes both: the name is the release tag without its
        // "v", the code grows with every release (major*1000000 +
        // minor*1000 + patch), as Android needs for updates.
        versionCode = (project.findProperty("linkerVersionCode") as String?)?.toInt() ?: 1
        versionName = (project.findProperty("linkerVersion") as String?) ?: "0.0.0-dev"
    }

    // Release APKs: one per ABI and a universal one (docs/android-plan.md
    // §6). Only when asked for, so debug builds in CI stay a single APK.
    if (project.hasProperty("linkerSplits")) {
        splits {
            abi {
                isEnable = true
                reset()
                include("arm64-v8a", "x86_64")
                isUniversalApk = true
            }
        }
    }

    // Release signing comes only from CI secrets (docs/android-plan.md §6):
    // release.yml writes the keystore to a temporary file and passes its
    // path and passwords as environment variables. Without them, release
    // builds stay unsigned.
    val keystore = System.getenv("ANDROID_KEYSTORE_FILE")
    if (keystore != null) {
        signingConfigs.create("release") {
            storeFile = file(keystore)
            storePassword = System.getenv("ANDROID_KEYSTORE_PASSWORD")
            keyAlias = System.getenv("ANDROID_KEY_ALIAS")
            keyPassword = System.getenv("ANDROID_KEY_PASSWORD")
        }
    }

    // A Play build (docs/android-plan.md §8, #223): -PlinkerPlay drops
    // QUERY_ALL_PACKAGES from release builds, which Google Play restricts.
    // The per-app picker then offers the apps with a launcher entry. The
    // GitHub APKs (release.yml) are built without it and keep the
    // permission. CI checks both.
    if (project.hasProperty("linkerPlay")) {
        sourceSets.getByName("release").manifest.srcFile("src/play/AndroidManifest.xml")
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            if (keystore != null) signingConfig = signingConfigs.getByName("release")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    kotlinOptions {
        jvmTarget = "17"
    }
    buildFeatures {
        compose = true
    }
    packaging {
        // Compress gomobile's stripped libraries in the APK. Android extracts
        // them at install time (more installed space, a smaller download).
        jniLibs.useLegacyPackaging = true
    }
}

dependencies {
    // make android-aar (scripts/android-aar.sh) builds it from mobile/linkerkit.
    implementation(files("libs/linkerkit.aar"))
    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(platform(libs.compose.bom))
    implementation(libs.compose.ui)
    implementation(libs.compose.material3)
    implementation(libs.compose.ui.tooling.preview)
    implementation(libs.glance.appwidget)
    implementation(libs.camera.camera2)
    implementation(libs.camera.lifecycle)
    implementation(libs.camera.view)
    implementation(libs.zxing.core)
    testImplementation(libs.junit)
    testImplementation(libs.org.json)
}
