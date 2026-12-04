// sendAnswer answers a question from the window, ahead of djinn (W1357): the question leaves the open ones at once,
// and the developer goes on to the next without waiting for the call; what djinn stored takes its place when it
// answers, and a refusal brings the question back as it was, in its place, the call's error thrown for the toast.
// A read or a watch message that left before the answer never brings it back meanwhile (store.answerAhead).
import { type Choice, Closer } from "../../gen/ts/plan/v1/plan_pb";
import type { Store } from "./store";

export async function sendAnswer(
  store: Store,
  wishId: string,
  id: string,
  choice: Choice,
  note: string,
): Promise<void> {
  const takeBack = store.answerAhead(wishId, id, {
    choice,
    note,
    actor: Closer.DEVELOPER,
  });
  try {
    const res = await store.clients.questions.answer({
      question: { ref: { case: "id", value: id } },
      choice,
      note,
      wishId,
      by: Closer.DEVELOPER,
    });
    if (res.question) store.putQuestion(res.question);
  } catch (error) {
    takeBack();
    throw error;
  }
}
