import { createClient } from "@acme/sdk";
import { readSession } from "./session";

const client = createClient("/api");
console.log(client, readSession());
