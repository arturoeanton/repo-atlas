package com.acme.shop

import io.ktor.server.application.*
import io.ktor.server.engine.*
import io.ktor.server.netty.*
import io.ktor.server.response.*
import io.ktor.server.routing.*

fun main() {
    embeddedServer(Netty, port = 8080) { module() }.start(wait = true)
}

fun Application.module() {
    routing {
        get("/health") { call.respondText("ok") }
        route("/api") {
            route("/customers") {
                get { call.respond(listOf<String>()) }
                get("{id}") { call.respondText(call.parameters["id"] ?: "") }
                post { call.respondText("created") }
            }
            orderRoutes()
        }
    }
}
