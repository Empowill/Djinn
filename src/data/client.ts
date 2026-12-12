// The clients of the djinn server, generated from the protos. The page reads the services in their own shapes: no
// model of its own sits between them and the screens.
import {
  Code,
  ConnectError,
  type Transport,
  createClient,
} from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";

import { DictationService } from "../../gen/ts/dictation/v1/dictation_pb";
import { LoadService } from "../../gen/ts/djinn/v1/load_pb";
import {
  CommandService,
  GateService,
  MachineService,
} from "../../gen/ts/machine/v1/machine_pb";
import {
  BlockService,
  InboxService,
  LeadService,
  MarkService,
  ProjectService,
  QuestionService,
  SkillService,
  TaskService,
  WishService,
} from "../../gen/ts/plan/v1/plan_pb";
import { TilasmService } from "../../gen/ts/plan/v1/tilasm_pb";
import { QueryService } from "../../gen/ts/query/v1/query_pb";
import { UiService } from "../../gen/ts/ui/v1/ui_pb";

// djinnTransport reaches the djinn server at baseUrl in the binary Protobuf format: against JSON, it encodes and
// decodes about three times faster on both ends (docs/transport.md). fetch replaces the global one, for the tests.
export function djinnTransport(
  baseUrl: string,
  fetch?: typeof globalThis.fetch,
): Transport {
  return createConnectTransport({ baseUrl, useBinaryFormat: true, fetch });
}

export function createClients(transport: Transport) {
  return {
    wishes: createClient(WishService, transport),
    lead: createClient(LeadService, transport),
    tasks: createClient(TaskService, transport),
    questions: createClient(QuestionService, transport),
    projects: createClient(ProjectService, transport),
    blocks: createClient(BlockService, transport),
    marks: createClient(MarkService, transport),
    skills: createClient(SkillService, transport),
    inbox: createClient(InboxService, transport),
    tilasms: createClient(TilasmService, transport),
    machine: createClient(MachineService, transport),
    gates: createClient(GateService, transport),
    commands: createClient(CommandService, transport),
    load: createClient(LoadService, transport),
    ui: createClient(UiService, transport),
    query: createClient(QueryService, transport),
    dictation: createClient(DictationService, transport),
  };
}

export type Clients = ReturnType<typeof createClients>;

// message is what to show of an error: the server's own words, without the code Connect puts in front.
export function message(error: unknown): string {
  if (error instanceof ConnectError) return error.rawMessage;
  if (error instanceof Error) return error.message;
  return String(error);
}

// unimplemented tells an error that says the service has no such call: an older djinn. Asking again changes nothing.
export function unimplemented(error: unknown): boolean {
  return error instanceof ConnectError && error.code === Code.Unimplemented;
}

// notFound tells an error that says the thing is gone, such as a task's events after djinn up restarted.
export function notFound(error: unknown): boolean {
  return error instanceof ConnectError && error.code === Code.NotFound;
}
