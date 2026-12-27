plugins {
    id("com.android.library")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "com.clashhalo.vpn"
    compileSdk = 36

    defaultConfig {
        // Decision (2026-11-08, user): minSdk 29 — Android 10. This matches
        // findConnectionOwner's API 29 requirement and the test device
        // (HarmonyOS 2.0, API 29); API 28 is outside the support range.
        minSdk = 29
        consumerProguardFiles("consumer-rules.pro")
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

kotlin {
    compilerOptions {
        jvmTarget = org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17
    }
}
