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
        versionCode = 1
        versionName = (project.findProperty("linkerVersion") as String?) ?: "0.0.0-dev"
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
        // gomobile's libgojni.so is already stripped (-s -w).
        jniLibs.useLegacyPackaging = false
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
    testImplementation(libs.junit)
    testImplementation(libs.org.json)
}
