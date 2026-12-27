/** Por que não dá para salvar, quando falta um número ou ele não é inteiro. */
export const WHOLE_NUMBERS = "Para salvar, preencha todos os campos com números inteiros."

/** Se todo campo de número do rascunho tem um inteiro: vazio e decimal não contam. */
export const allWhole = (draft: object) =>
  Object.values(draft).every((value) => typeof value !== "number" || Number.isInteger(value))
