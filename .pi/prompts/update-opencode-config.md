Look at llama-swap.yml and update the opencode config based on the entries:

- opencode: /app/agent-container/home/assistant/.config/opencode/opencode.json

Use `capabilities` (context, `in` modalities) of each llama-swap.yml entry for the limits and capabilities.
Use the same ordering of the models in the json file as in the llama-swap.yml

After updating the json file apply formatting with prettier

(pi needs no update: the pi-llama-swap extension discovers models, context, image input and `metadata.reasoning_levels` from llama-swap's /v1/models)
