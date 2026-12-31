// The one door from the interface to core: list the chats, start a reply, save a
// setting. Core operations, their names, and who overrides them are on the Go
// side (internal/plugins/operations.go).
import * as PluginSvc from "../bindings/github.com/thinagent-project/thinagent/internal/plugins/service.js";
import {action} from "./parts.js";

/** operation(name, params, caller): caller is a plugin id, or "" for the app itself. */
export const operation = action(
    "operation",
    "Every request the interface makes to core, by operation name",
    (name, params = {}, caller = "") => PluginSvc.Operation(caller, name, params),
);
