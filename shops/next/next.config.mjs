export default {
  headers: () => [{
    source: "/buy",
    headers: [
      { key: "Access-Control-Allow-Origin", value: "*" },
      { key: "Access-Control-Allow-Headers", value: "PAYMENT-SIGNATURE" },
      { key: "Access-Control-Expose-Headers", value: "PAYMENT-REQUIRED, PAYMENT-RESPONSE" },
    ],
  }],
};
