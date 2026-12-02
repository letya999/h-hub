variable "IMAGE_PREFIX" {
  default = "hhub-"
}

variable "IMAGE_TAG" {
  default = "local"
}

variable "SQLCIPHER_BASE" {
  default = ""
}

variable "HERMES_BASE" {
  default = ""
}

group "default" {
  targets = ["services", "hubctl", "credential-broker", "scripted-model", "terminal-worker", "dev"]
}

target "_static" {
  dockerfile = "deploy/svc.Dockerfile"
  args = { HERMES_BASE = HERMES_BASE }
}

target "services" {
  inherits = ["_static"]
  name = service
  matrix = {
    service = ["identity-hub", "task-engine", "channel-hub", "spawn-controller", "harness-runtime", "model-gateway", "tool-hub", "memory-hub", "egress-gateway", "ingress-gateway"]
  }
  args = { SVC = service }
  target = contains(["tool-hub", "harness-runtime", "egress-gateway"], service) ? service : "service"
  tags = ["${IMAGE_PREFIX}${service}:${IMAGE_TAG}"]
}

target "hubctl" {
  inherits = ["_static"]
  target = "hubctl"
  tags = ["${IMAGE_PREFIX}hubctl:${IMAGE_TAG}"]
}

target "scripted-model" {
  inherits = ["_static"]
  target = "scripted-model"
  tags = ["${IMAGE_PREFIX}scripted-model:${IMAGE_TAG}"]
}

target "static" {
  inherits = ["_static"]
  target = "static"
}

target "terminal-worker" {
  dockerfile = "deploy/terminal-worker.Dockerfile"
  contexts = { binaries = "target:static" }
  tags = ["${IMAGE_PREFIX}terminal-worker:${IMAGE_TAG}"]
}

target "credential-broker" {
  dockerfile = "deploy/broker.Dockerfile"
  args = { SQLCIPHER_BASE = SQLCIPHER_BASE }
  tags = ["${IMAGE_PREFIX}credential-broker:${IMAGE_TAG}"]
}

target "dev" {
  dockerfile = "deploy/dev.Dockerfile"
  args = { SQLCIPHER_BASE = SQLCIPHER_BASE }
  tags = ["${IMAGE_PREFIX}dev:${IMAGE_TAG}"]
}

target "hermes" {
  inherits = ["_static"]
  target = "hermes"
  tags = ["${IMAGE_PREFIX}hermes:${IMAGE_TAG}"]
}
