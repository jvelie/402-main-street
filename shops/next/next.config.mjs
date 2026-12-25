export default {
  headers: () => [
    {
      source: "/(menu|buy)",
      headers: [
        { key: "Access-Control-Allow-Origin", value: "*" },
        { key: "Access-Control-Allow-Headers", value: "*" },
        { key: "Access-Control-Expose-Headers", value: "PAYMENT-REQUIRED, PAYMENT-RESPONSE" },
      ],
    },
  ],
};
