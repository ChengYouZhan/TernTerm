plugins {
    id("com.android.application")
}

// -PappVersion=1.6.0 (the CI passes the tag); otherwise the version in the Go code.
val appVersion: String = (findProperty("appVersion") as String?)?.removePrefix("v")
    ?: Regex("""Version\s*=\s*"([^"]+)"""")
        .find(rootDir.resolve("../internal/version/version.go").readText())!!.groupValues[1]

// 1.6.2 -> 10602. Android only installs an update whose code is higher.
fun versionCodeOf(version: String): Int {
    val (major, minor, patch) = Regex("""^(\d+)\.(\d+)\.(\d+)""").find(version)
        ?.destructured ?: error("version $version is not like 1.2.3")
    return major.toInt() * 10000 + minor.toInt() * 100 + patch.toInt()
}

// The release key comes from the environment, so it is never in the repository.
val keystore: String? = System.getenv("ANDROID_KEYSTORE_FILE")?.ifEmpty { null }

android {
    namespace = "io.github.chengyouzhan.ternterm"
    compileSdk = 37
    ndkVersion = property("ndkVersion") as String

    defaultConfig {
        applicationId = "io.github.chengyouzhan.ternterm"
        minSdk = 26
        targetSdk = 36
        versionCode = versionCodeOf(appVersion)
        versionName = appVersion
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
    }
    signingConfigs {
        if (keystore != null) {
            create("release") {
                storeFile = file(keystore)
                storePassword = System.getenv("ANDROID_KEYSTORE_PASSWORD")
                keyAlias = System.getenv("ANDROID_KEY_ALIAS")
                keyPassword = System.getenv("ANDROID_KEY_PASSWORD")
            }
        }
    }
    buildTypes {
        debug {
            // Installs next to the released app.
            applicationIdSuffix = ".debug"
            versionNameSuffix = "-debug"
        }
        release {
            isMinifyEnabled = false
            signingConfig = signingConfigs.findByName("release")
            // Phones only; x86_64 is for the emulator.
            ndk { abiFilters += "arm64-v8a" }
        }
    }
    buildFeatures { buildConfig = true }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

dependencies {
    implementation(files("libs/ternterm-core.aar"))
    implementation("androidx.core:core-ktx:1.16.0")
    implementation("androidx.activity:activity:1.10.1")
    implementation("androidx.webkit:webkit:1.14.0")
    androidTestImplementation("androidx.test:runner:1.6.2")
    androidTestImplementation("androidx.test.ext:junit:1.2.1")
}

// Both are built outside Gradle; say how instead of failing obscurely.
val checkInputs = tasks.register("checkInputs") {
    val needed = mapOf(
        file("libs/ternterm-core.aar") to "./scripts/android-core.sh",
        file("src/main/assets/www/mobile.html") to "npm run build:mobile (in frontend/)",
    )
    doLast {
        for ((f, how) in needed) if (!f.exists()) throw GradleException("$f is missing: run $how first")
    }
}
tasks.named("preBuild") { dependsOn(checkInputs) }
