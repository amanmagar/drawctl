import http from "node:http";
import { Worker } from "node:worker_threads";
import express from "express";
import { WebSocketServer } from "ws";
import * as grpc from "@grpc/grpc-js";
import { JobQueue } from "@acme/shared";
import { chargeBilling } from "@acme/shared/client";
import { registerRoutes } from "./routes.js";

// Comment should not trigger: process.env.COMMENT_IGNORED_SECRET
const fakeLiteral = "process.env.STRING_IGNORED_SECRET";

export function startGateway(): void {
  const jwtSecret = process.env.GATEWAY_JWT_SECRET;
  const dbUrl = process.env["DATABASE_URL"];
  if (!jwtSecret || !dbUrl) {
    throw new Error("missing config");
  }

  const app = express();
  registerRoutes(app, new JobQueue());
  const httpServer = http.createServer(app);
  httpServer.listen(8080);

  new WebSocketServer({ port: 8081 });

  const grpcServer = new grpc.Server();
  grpcServer.bindAsync("0.0.0.0:50051", grpc.ServerCredentials.createInsecure(), () => {});

  new Worker("./worker.js");
  void chargeBilling("order-1");
  void fakeLiteral;
}
