import { useQueryClient, type QueryKey } from "@tanstack/react-query"

const text = (value: unknown) => JSON.stringify(value)

/**
 * Para o que a API grava inteiro e sem revisão: antes de gravar, relê o que está
 * salvo e o compara com aquilo de que o rascunho partiu. Se outra pessoa o mudou,
 * não grava: o que vale agora entra na tela, o rascunho recomeça e `useDraft`
 * avisa. Entre reler e gravar sobra um instante, que só o servidor fecharia.
 */
export function useCheckedSave<View, Rules>(
  queryKey: QueryKey,
  read: () => Promise<View>,
  /** A parte do que se lê que o formulário grava. */
  rulesOf: (view: View) => Rules
) {
  const queryClient = useQueryClient()
  return async (base: Rules, next: Rules, write: () => Promise<unknown>) => {
    const view = await read().catch((err: Error) => {
      throw new Error(`Nada foi salvo, porque não deu para conferir se outra pessoa mudou estas opções. ${err.message}`)
    })
    const now = text(rulesOf(view))
    // Já está como a pessoa quer: é a gravação anterior dela, ou alguém escolheu o mesmo.
    if (now !== text(base) && now !== text(next)) {
      // Uma leitura mais antiga ainda a caminho poria de volta o que não vale mais.
      await queryClient.cancelQueries({ queryKey, exact: true })
      queryClient.setQueryData(queryKey, view)
      throw new Error("Outra pessoa salvou estas opções enquanto você mudava as suas.")
    }
    await write()
  }
}
