plugins { kotlin("jvm") version "1.9.20"; id("io.ktor.plugin") version "2.3.6" }
dependencies { implementation("io.ktor:ktor-server-core-jvm"); implementation("io.ktor:ktor-server-netty-jvm") }
