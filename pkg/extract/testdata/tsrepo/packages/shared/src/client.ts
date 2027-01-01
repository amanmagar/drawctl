export async function chargeBilling(orderId: string): Promise<void> {
  const token = process.env["SHARED_API_TOKEN"] ?? "";
  await fetch("https://billing.internal:8443/v1/charges", {
    method: "POST",
    headers: { authorization: token },
    body: JSON.stringify({ orderId }),
  });
}
