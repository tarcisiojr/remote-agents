/** Num celular, voltar a um campo de texto abriria o teclado sem ninguém pedir. */
export const opensKeyboard = (el: Element) =>
  el.matches("input, textarea") && window.matchMedia("(pointer: coarse)").matches
