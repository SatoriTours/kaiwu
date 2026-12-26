pluginManagement {
    repositories { google(); mavenCentral(); gradlePluginPortal() }
    resolutionStrategy.eachPlugin {
        val module = when (requested.id.id) {
            "com.android.application", "com.android.kotlin.multiplatform.library" -> "com.android.tools.build:gradle:9.0.1"
            "org.jetbrains.kotlin.multiplatform" -> "org.jetbrains.kotlin:kotlin-gradle-plugin:2.3.20"
            "org.jetbrains.kotlin.plugin.compose" -> "org.jetbrains.kotlin:compose-compiler-gradle-plugin:2.3.20"
            "org.jetbrains.compose" -> "org.jetbrains.compose:compose-gradle-plugin:1.10.1"
            else -> null
        }
        if (module != null) useModule(module)
    }
}
dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories { google(); mavenCentral() }
}
rootProject.name = "Kaiwu"
include(":app", ":shared")
