plugins {
    id("com.android.application")
    // The Flutter Gradle Plugin must be applied after the Android and Kotlin Gradle plugins.
    id("dev.flutter.flutter-gradle-plugin")
}

android {
    namespace = "dev.godbtw.brod"

    // resValue brod_tv (ТВ-сборка) в defaultConfig: без этого AGP отвергает его («custom resource values, but the feature is disabled»)
    buildFeatures {
        resValues = true
    }
    compileSdk = flutter.compileSdkVersion
    ndkVersion = flutter.ndkVersion

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    defaultConfig {
        // TODO: Specify your own unique Application ID (https://developer.android.com/studio/build/application-id.html).
        applicationId = "dev.godbtw.brod"
        // You can update the following values to match your application needs.
        // For more information, see: https://flutter.dev/to/review-gradle-config.
        minSdk = flutter.minSdkVersion
        targetSdk = flutter.targetSdkVersion
        // Uses the version code from pubspec.yaml. When using split APKs, 1000 * ABI_VERSION
        // is added automatically by Flutter. (https://developer.android.com/studio/build/configure-apk-splits#configure-APK-versions)
        // You can force using the value of versionCode by specifying the `-P force-version-code-ignoring-abi=true`
        // flag during build.
        versionCode = flutter.versionCode
        versionName = flutter.versionName
        // ТВ-сборка (scripts/build-android-local.sh tv|tv-apk ставит BROD_TV=1): ядро узнаёт об этом при старте и берёт обновления из ТВ-манифеста
        // под ключом android-tv-arm64 (CoreHost.kt -> Androidcore.setTVBuild). Dart-флаг BROD_TV до Kotlin и Go не доходит, а ядро стартует и без интерфейса.
        resValue("bool", "brod_tv", if (System.getenv("BROD_TV") == "1") "true" else "false")
    }

    // Подпись release: постоянный ключ из окружения (CI, секреты репозитория). Без него release-сборка падает (APK с отладочным ключом
    // не встанет поверх настоящего); осознанно собрать с отладочным ключом — BROD_ALLOW_DEBUG_SIGNING=1.
    // Постоянный ключ нужен, чтобы обновления ставились поверх без удаления приложения и его данных.
    val brodKeystore = System.getenv("BROD_KEYSTORE")
    // BROD_UNSIGNED=1 — release без подписи вообще (app-release-unsigned.apk); его подписывает отдельное задание CI
    val brodUnsigned = System.getenv("BROD_UNSIGNED") == "1" && brodKeystore == null
    signingConfigs {
        if (brodKeystore != null) {
            create("brod") {
                storeFile = file(brodKeystore)
                storePassword = System.getenv("BROD_KS_PASS")
                keyAlias = System.getenv("BROD_KEY_ALIAS") ?: "brod"
                keyPassword = System.getenv("BROD_KS_PASS")
            }
        }
    }

    gradle.taskGraph.whenReady {
        if (allTasks.any { it.name == "packageRelease" } && brodKeystore == null && !brodUnsigned && System.getenv("BROD_ALLOW_DEBUG_SIGNING") != "1") {
            throw GradleException("release без ключа подписи: задайте BROD_KEYSTORE и BROD_KS_PASS (BROD_UNSIGNED=1 для неподписанного APK, BROD_ALLOW_DEBUG_SIGNING=1 для отладочного ключа)")
        }
    }

    buildTypes {
        release {
            signingConfig = when {
                brodKeystore != null -> signingConfigs.getByName("brod")
                brodUnsigned -> null
                else -> signingConfigs.getByName("debug")
            }
        }
    }
}

kotlin {
    compilerOptions {
        jvmTarget = org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17
    }
}

dependencies {
    // ядро (androidcore + libbox), собирается в CI: gomobile bind, см. .github/workflows/build.yml
    implementation(fileTree(mapOf("dir" to "libs", "include" to listOf("*.aar"))))
    // FileProvider для «Поделиться журналом»
    implementation("androidx.core:core:1.13.1")
}

flutter {
    source = "../.."
}
