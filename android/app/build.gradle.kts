plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
}

android {
    namespace = "io.github.taosama.collie"
    compileSdk = 36

    defaultConfig {
        applicationId = "io.github.taosama.collie"
        minSdk = 36
        targetSdk = 36
        versionCode = providers.environmentVariable("ANDROID_VERSION_CODE").orNull?.toInt() ?: 1
        versionName = providers.environmentVariable("ANDROID_VERSION_NAME").getOrElse("0.1.0")
        resValue("string", "app_name", "Collie")
    }

    flavorDimensions += "environment"
    productFlavors {
        create("dev") {
            dimension = "environment"
            applicationIdSuffix = ".dev"
            versionNameSuffix = "-dev"
            resValue("string", "app_name", "Collie Dev")
        }
        create("prod") {
            dimension = "environment"
        }
    }

    val signingValues = listOf(
        "ANDROID_KEYSTORE_PATH", "ANDROID_KEYSTORE_PASSWORD", "ANDROID_KEY_ALIAS", "ANDROID_KEY_PASSWORD",
    ).map { providers.environmentVariable(it).orNull }
    if (signingValues.all { !it.isNullOrBlank() }) {
        signingConfigs.create("release") {
            storeFile = file(requireNotNull(signingValues[0]))
            storePassword = signingValues[1]
            keyAlias = signingValues[2]
            keyPassword = signingValues[3]
        }
        buildTypes.getByName("release").signingConfig = signingConfigs.getByName("release")
    }

    buildFeatures {
        compose = true
        resValues = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_21
        targetCompatibility = JavaVersion.VERSION_21
    }
}

androidComponents {
    beforeVariants { variant ->
        val environment = variant.productFlavors.single().second
        variant.enable = (environment == "dev" && variant.buildType == "debug") ||
            (environment == "prod" && variant.buildType == "release")
    }
}

kotlin {
    jvmToolchain(21)
}

dependencies {
    implementation(platform("androidx.compose:compose-bom:2026.05.00"))
    implementation("androidx.activity:activity-compose:1.13.0")
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.ui:ui")
    implementation("androidx.datastore:datastore-preferences:1.2.1")
    implementation("androidx.glance:glance-appwidget:1.1.1")
    implementation("androidx.lifecycle:lifecycle-process:2.10.0")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.10.0")
    implementation("androidx.work:work-runtime-ktx:2.11.2")
    implementation("com.squareup.okhttp3:okhttp:4.12.0")

    testImplementation("junit:junit:4.13.2")
    testImplementation("org.json:json:20250517")
    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.10.2")
    testImplementation("org.robolectric:robolectric:4.18.1")
}

tasks.register("testDebugUnitTest") { dependsOn("testDevDebugUnitTest") }
tasks.register("lintDebug") { dependsOn("lintDevDebug") }

val checkSourceFileLengths = tasks.register("checkSourceFileLengths") {
    val sourceFiles = fileTree("src") { include("**/*.kt", "**/*.java") }
    inputs.files(sourceFiles)
    doLast {
        val maxLines = 500
        val oversized = sourceFiles.files.mapNotNull { source ->
            val lineCount = source.useLines { it.count() }
            if (lineCount > maxLines) "${source.relativeTo(projectDir)} ($lineCount lines)" else null
        }.sorted()
        check(oversized.isEmpty()) {
            "Android source files exceeding $maxLines lines:\n${oversized.joinToString("\n")}"
        }
    }
}

tasks.named("testDebugUnitTest") { dependsOn(checkSourceFileLengths) }
