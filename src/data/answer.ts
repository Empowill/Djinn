// sendAnswer answers a question from the window, ahead of djinn (W1357): the question leaves the open ones at once,
// and the developer goes on to the next without waiting for the call; what djinn stored takes its place when it
// answers, and a refusal brings the question back as it was, in its place, the call's error thrown for the toast.
// A read or a watch message that left before the answer never brings it back meanwhile (store.answerAhead). An
// answer djinn stores as a round, not an answer (an Iterate option within its rounds), comes back open: the copy
// shown ahead is taken back first, or it would hold the question answered against every copy from djinn. The files
// joined to the note go with it (QuestionServiceAnswerRequest.files).
import type { MessageInitShape } from "@bufbuild/protobuf";

import {
  type Choice,
  Closer,
  type LeadFileSchema,
} from "../../gen/ts/plan/v1/plan_pb";
import type { Store } from "./store";

export async function sendAnswer(
  store: Store,
  wishId: string,
  id: string,
  choice: Choice,
  note: string,
  files: MessageInitShape<typeof LeadFileSchema>[] = [],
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
      files,
    });
    const stored = res.question;
    if (stored && !stored.answer && !stored.withdrawal) takeBack();
    if (stored) store.putQuestion(stored);
  } catch (error) {
    takeBack();
    throw error;
  }
}
