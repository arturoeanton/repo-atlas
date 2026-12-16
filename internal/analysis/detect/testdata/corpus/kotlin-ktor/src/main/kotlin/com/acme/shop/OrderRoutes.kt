package com.acme.shop

import io.ktor.server.application.*
import io.ktor.server.response.*
import io.ktor.server.routing.*

fun Route.orderRoutes() {
    route("/orders") {
        get { call.respond(listOf<String>()) }
        delete("{id}") { call.respondText("deleted") }
    }
}
