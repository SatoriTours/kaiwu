plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
}

val channel = providers.gradleProperty("channel").getOrElse("dev")
require(channel in setOf("dev", "stable"))
val buildNumber = providers.gradleProperty("versionCode").getOrElse("1").toInt()
require(buildNumber in 1..2100000000)

android {
    namespace = "cn.kaiwu.workbench"
    compileSdk = 36
    defaultConfig {
        applicationId = if (channel == "dev") "cn.kaiwu.workbench.dev" else "cn.kaiwu.workbench"
        minSdk = 28
        targetSdk = 36
        versionCode = buildNumber
        versionName = providers.gradleProperty("versionName").getOrElse("dev.local")
        buildConfigField("boolean", "DEV_CHANNEL", (channel == "dev").toString())
        resValue("string", "app_name", if (channel == "dev") "开悟开发版" else "开悟")
    }
    buildFeatures {
        compose = true
        buildConfig = true
        resValues = true
    }
    buildTypes {
        debug { applicationIdSuffix = ".debug" }
    }
}
dependencies {
    implementation(project(":shared"))
    implementation("androidx.activity:activity-compose:1.12.4")
    implementation("androidx.compose.foundation:foundation:1.10.2")
    implementation("org.jetbrains.kotlinx:kotlinx-serialization-json:1.10.0")
    implementation("androidx.compose.material3:material3-android:1.4.0")
    implementation("androidx.lifecycle:lifecycle-viewmodel-ktx:2.10.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.10.2")
    implementation("com.squareup.okhttp3:okhttp:4.12.0")
    testImplementation("junit:junit:4.13.2")
}
