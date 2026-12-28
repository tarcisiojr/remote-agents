import { describe, expect, it } from "vitest"

import { availableActions, isBusy, sandboxStageText, sandboxStatusText, SANDBOX_STATE_LABEL } from "./sandbox-state"

describe("sandbox-state", () => {
  it("classifica estados ocupados", () => {
    expect(isBusy("provisioning")).toBe(true)
    expect(isBusy("deleting")).toBe(true)
    expect(isBusy("running")).toBe(false)
    expect(isBusy("failed")).toBe(false)
  })

  it("oferece só as ações válidas para cada estado", () => {
    expect(availableActions("running")).toEqual(["suspend", "delete"])
    expect(availableActions("suspended")).toEqual(["resume", "delete"])
    expect(availableActions("failed")).toEqual(["resume", "delete"])
    expect(availableActions("provisioning")).toEqual(["delete"])
    expect(availableActions("resuming")).toEqual(["suspend", "delete"])
    expect(availableActions("suspending")).toEqual([])
    expect(availableActions("deleting")).toEqual([])
  })

  it("diz a etapa só enquanto a sandbox liga e se a conhece", () => {
    expect(sandboxStageText("provisioning", "node")).toBe("esperando espaço no cluster")
    expect(sandboxStageText("resuming", "disks")).toBe("conectando os discos")
    expect(sandboxStageText("provisioning")).toBeNull()
    expect(sandboxStageText("running", "node")).toBeNull()
    expect(sandboxStageText("provisioning", "outra" as "node")).toBeNull()
  })

  it("descreve o status considerando a conexão", () => {
    expect(sandboxStatusText("running", true)).toBeNull()
    expect(sandboxStatusText("running", false)).toBe("conectando")
    expect(sandboxStatusText("suspended", false)).toBe(SANDBOX_STATE_LABEL.suspended)
    expect(sandboxStatusText("failed", false)).toBe("falhou")
    expect(sandboxStatusText("failed", false, "home")).toBe("sem ambiente")
    expect(sandboxStatusText("failed", false, "workspace")).toBe("perdida")
  })
})
