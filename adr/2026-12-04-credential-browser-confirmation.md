# Confirm public credential entry from the linked chat

Status: accepted (owner decision D5). Evidence follows `adr.ingress-ownership.paired-form` and `adr.credential-intake.attempt-revision` in the [proof register](../docs/proof.md).

The public link opens a first-party page. An explicit browser action creates one candidate with a scoped session hash and an expiry. The page and a private Telegram prompt display the same comparison code. Channel-hub derives the code at send time. Its delivery row contains the prompt and its request link holds only routing data. Confirmation requires the callback on that message from the exact linked user, owner and space. Broker validates the current candidate before exposing schema or HPKE key. A refusal or twelve failed comparison attempts blocks the candidate. ToolHub offers the approved form replacement action in the same chat. Broker retires the old request before ToolHub can switch to the replacement.

After a first verified account binding, the private chat displays the provider account and offers to reject it. Rejection retires the exact new binding and discards material created solely for it. Other bindings and their active material keep their own lifecycle. The public page uses the existing state machine and sender. The loopback mock uses its approval-bound ticket.
