plugins {
    id("org.jetbrains.kotlin.multiplatform")
    id("com.android.kotlin.multiplatform.library")
    id("org.jetbrains.compose")
    id("org.jetbrains.kotlin.plugin.compose")
}
kotlin {
    androidLibrary {
        namespace = "cn.kaiwu.shared"
        compileSdk = 36
        minSdk = 28
        withHostTestBuilder {}.configure {}
    }
    sourceSets.commonMain.dependencies {
        implementation("org.jetbrains.compose.material3:material3:1.9.0")
    }
}
